package wiiudownloader

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"
)

const (
	maxRetries             = 5
	retryDelay             = 5 * time.Second
	maxConcurrentDownloads = 4
)

var (
	errCancel       = fmt.Errorf("cancelled download")
	downloadTimeout = 30 * time.Second
)

type watchdogReader struct {
	io.Reader
	timer *time.Timer
}

func (r *watchdogReader) Read(p []byte) (int, error) {
	if !r.timer.Stop() {
		select {
		case <-r.timer.C:
		default:
		}
	}
	r.timer.Reset(downloadTimeout)
	return r.Reader.Read(p)
}

type ProgressReporter interface {
	SetGameTitle(title string)
	UpdateDownloadProgress(downloaded int64, filename string)
	UpdateDecryptionProgress(progress float64)
	Cancelled() bool
	SetCancelled()
	// Done returns a channel that is closed once the operation is cancelled.
	// It lets download loops wait for cancellation without polling.
	Done() <-chan struct{}
	SetDownloadSize(size int64)
	ResetTotals()
	MarkFileAsDone(filename string)
	SetTotalDownloadedForFile(filename string, downloaded int64)
	SetStartTime(startTime time.Time)
}

type pauseAwareReporter interface {
	WaitIfPaused() bool
}

func waitUntilResumed(progressReporter ProgressReporter) bool {
	if progressReporter == nil {
		return true
	}
	if waiter, ok := progressReporter.(pauseAwareReporter); ok {
		return waiter.WaitIfPaused()
	}
	return !progressReporter.Cancelled()
}

func isCancelled(progressReporter ProgressReporter) bool {
	return progressReporter != nil && progressReporter.Cancelled()
}

func shouldRetry(progressReporter ProgressReporter, doRetries bool, attempt int) bool {
	return doRetries && attempt < maxRetries && waitUntilResumed(progressReporter)
}

func retrySleep(ctx context.Context, progressReporter ProgressReporter) bool {
	timer := time.NewTimer(retryDelay)
	defer timer.Stop()
	var reporterDone <-chan struct{}
	if progressReporter != nil {
		reporterDone = progressReporter.Done()
	}
	select {
	case <-timer.C:
		return !isCancelled(progressReporter)
	case <-ctx.Done():
		return false
	case <-reporterDone:
		return false
	}
}

func monitorCancellation(ctx context.Context, cancel context.CancelFunc, progressReporter ProgressReporter) func() {
	done := make(chan struct{})
	var reporterCancelled <-chan struct{}
	if progressReporter != nil {
		reporterCancelled = progressReporter.Done()
	}
	go func() {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-reporterCancelled:
			cancel()
			return
		}
	}()
	return func() {
		close(done)
	}
}

func responseExpectedSize(resp *http.Response, existingOffset int64, expectedSize int64) int64 {
	if expectedSize > 0 {
		return expectedSize
	}
	if resp.ContentLength >= 0 {
		if existingOffset > 0 && resp.StatusCode == http.StatusPartialContent {
			return existingOffset + resp.ContentLength
		}
		return resp.ContentLength
	}
	return 0
}

func responseRangeStart(resp *http.Response) (int64, bool) {
	if resp.StatusCode != http.StatusPartialContent {
		return 0, false
	}
	var start, end, total int64
	if _, err := fmt.Sscanf(resp.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil {
		return 0, false
	}
	return start, true
}

func acceptsRangedBodyWithStatusOK(resp *http.Response, existingOffset int64, expectedSize int64) bool {
	if existingOffset <= 0 || resp.StatusCode != http.StatusOK || expectedSize <= 0 || resp.ContentLength < 0 {
		return false
	}
	return expectedSize-existingOffset == resp.ContentLength
}

func validateExistingDownload(dstPath string, opts downloadOptions) error {
	if err := finalFileSizeMatches(dstPath, opts.ExpectedSize); err != nil {
		return err
	}
	if opts.Validate != nil {
		return opts.Validate(dstPath)
	}
	return nil
}

func downloadFileWithOptions(ctx context.Context, progressReporter ProgressReporter, client *http.Client, downloadURL, dstPath string, opts downloadOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	basePath := filepath.Base(dstPath)

	if _, err := os.Stat(dstPath); err == nil {
		if err := validateExistingDownload(dstPath, opts); err == nil {
			if progressReporter != nil {
				progressReporter.SetTotalDownloadedForFile(basePath, opts.ExpectedSize)
				progressReporter.MarkFileAsDone(basePath)
			}
			return nil
		}
		if err := os.Remove(dstPath); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	for attempt := 1; attempt <= maxRetries; attempt++ {
		if !waitUntilResumed(progressReporter) {
			return errCancel
		}

		state, existingOffset, err := prepareDownloadState(dstPath, downloadURL, opts.ExpectedSize, opts.AllowResume, opts.SegmentSize)
		if err != nil {
			return err
		}

		attemptCtx, cancel := context.WithCancel(ctx)
		stopMonitor := monitorCancellation(attemptCtx, cancel, progressReporter)

		req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, downloadURL, nil)
		if err != nil {
			stopMonitor()
			cancel()
			return err
		}
		if opts.UserAgent != "" {
			req.Header.Set("User-Agent", opts.UserAgent)
		}
		if existingOffset > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", existingOffset))
		}

		resp, err := client.Do(req)
		if err != nil {
			stopMonitor()
			cancel()
			if isCancelled(progressReporter) {
				return errCancel
			}
			if shouldRetry(progressReporter, opts.DoRetries, attempt) {
				if !retrySleep(ctx, progressReporter) {
					return errCancel
				}
				continue
			}
			return err
		}

		if existingOffset > 0 && resp.StatusCode == http.StatusPartialContent {
			start, ok := responseRangeStart(resp)
			if !ok || start != existingOffset {
				resp.Body.Close()
				stopMonitor()
				cancel()
				if err := cleanupPartialDownload(dstPath); err != nil {
					return err
				}
				if shouldRetry(progressReporter, opts.DoRetries, attempt) {
					if !retrySleep(ctx, progressReporter) {
						return errCancel
					}
					continue
				}
				return fmt.Errorf("download resume failed: unexpected content-range")
			}
		}

		if acceptsRangedBodyWithStatusOK(resp, existingOffset, opts.ExpectedSize) {
		} else if existingOffset > 0 && resp.StatusCode == http.StatusOK {
			if err := cleanupPartialDownload(dstPath); err != nil {
				resp.Body.Close()
				stopMonitor()
				cancel()
				return err
			}
			state, existingOffset, err = prepareDownloadState(dstPath, downloadURL, opts.ExpectedSize, opts.AllowResume, opts.SegmentSize)
			if err != nil {
				resp.Body.Close()
				stopMonitor()
				cancel()
				return err
			}
		}

		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			resp.Body.Close()
			stopMonitor()
			cancel()
			if shouldRetry(progressReporter, opts.DoRetries, attempt) {
				if !retrySleep(ctx, progressReporter) {
					return errCancel
				}
				continue
			}
			return fmt.Errorf("download error after %d attempts, status code: %d", attempt, resp.StatusCode)
		}

		expectedSize := responseExpectedSize(resp, existingOffset, opts.ExpectedSize)
		if state != nil {
			if state.ExpectedSize > 0 && expectedSize > 0 && state.ExpectedSize != expectedSize {
				resp.Body.Close()
				stopMonitor()
				cancel()
				if err := cleanupPartialDownload(dstPath); err != nil {
					return err
				}
				if shouldRetry(progressReporter, opts.DoRetries, attempt) {
					if !retrySleep(ctx, progressReporter) {
						return errCancel
					}
					continue
				}
				return fmt.Errorf("download size mismatch: expected %d, got %d", state.ExpectedSize, expectedSize)
			}
			if expectedSize > 0 {
				state.ExpectedSize = expectedSize
			}
			lastModified := resp.Header.Get("Last-Modified")
			if state.LastModified != "" && lastModified != "" && state.LastModified != lastModified && existingOffset > 0 {
				resp.Body.Close()
				stopMonitor()
				cancel()
				if err := cleanupPartialDownload(dstPath); err != nil {
					return err
				}
				if shouldRetry(progressReporter, opts.DoRetries, attempt) {
					if !retrySleep(ctx, progressReporter) {
						return errCancel
					}
					continue
				}
				return fmt.Errorf("download source changed while resuming")
			}
			if lastModified != "" {
				state.LastModified = lastModified
			}
			etag := resp.Header.Get("ETag")
			if state.ETag != "" && etag != "" && state.ETag != etag && existingOffset > 0 {
				resp.Body.Close()
				stopMonitor()
				cancel()
				if err := cleanupPartialDownload(dstPath); err != nil {
					return err
				}
				if shouldRetry(progressReporter, opts.DoRetries, attempt) {
					if !retrySleep(ctx, progressReporter) {
						return errCancel
					}
					continue
				}
				return fmt.Errorf("download source changed while resuming")
			}
			if etag != "" {
				state.ETag = etag
			}
			if err := saveDownloadState(statePathFor(dstPath), *state); err != nil {
				resp.Body.Close()
				stopMonitor()
				cancel()
				return err
			}
		}

		partPath := partPathFor(dstPath)
		file, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			resp.Body.Close()
			stopMonitor()
			cancel()
			return err
		}
		if existingOffset == 0 {
			if err := file.Truncate(0); err != nil {
				file.Close()
				resp.Body.Close()
				stopMonitor()
				cancel()
				return err
			}
		}
		if _, err := file.Seek(existingOffset, io.SeekStart); err != nil {
			file.Close()
			resp.Body.Close()
			stopMonitor()
			cancel()
			return err
		}

		timer := time.AfterFunc(downloadTimeout, cancel)
		if progressReporter != nil {
			progressReporter.SetTotalDownloadedForFile(basePath, existingOffset)
		}

		var underlyingWriter io.Writer = file
		var stateWriter *resumeStateWriter
		if state != nil {
			stateWriter, err = newResumeStateWriter(file, state, statePathFor(dstPath))
			if err != nil {
				file.Close()
				resp.Body.Close()
				stopMonitor()
				cancel()
				return err
			}
			underlyingWriter = stateWriter
		}

		writerProgress := newWriterProgress(underlyingWriter, progressReporter, basePath)
		watchdog := &watchdogReader{Reader: resp.Body, timer: timer}

		_, err = io.Copy(writerProgress, watchdog)
		timer.Stop()
		stopMonitor()
		resp.Body.Close()

		if err != nil {
			writerProgress.Close()
			if stateWriter != nil {
				if finalizeErr := stateWriter.Finalize(); finalizeErr != nil {
					file.Close()
					cancel()
					return finalizeErr
				}
			}
			file.Close()
			cancel()
			if isCancelled(progressReporter) {
				return errCancel
			}
			if shouldRetry(progressReporter, opts.DoRetries, attempt) {
				if !retrySleep(ctx, progressReporter) {
					return errCancel
				}
				continue
			}
			return err
		}

		if err := writerProgress.Close(); err != nil {
			file.Close()
			cancel()
			return err
		}
		if stateWriter != nil {
			if err := stateWriter.Finalize(); err != nil {
				file.Close()
				cancel()
				return err
			}
		}
		if err := file.Close(); err != nil {
			cancel()
			return err
		}
		if err := finalFileSizeMatches(partPath, expectedSize); err != nil {
			cancel()
			if shouldRetry(progressReporter, opts.DoRetries, attempt) {
				if !retrySleep(ctx, progressReporter) {
					return errCancel
				}
				continue
			}
			return err
		}
		if opts.Validate != nil {
			if err := opts.Validate(partPath); err != nil {
				cancel()
				if cleanupErr := cleanupPartialDownload(dstPath); cleanupErr != nil {
					return cleanupErr
				}
				if shouldRetry(progressReporter, opts.DoRetries, attempt) {
					if !retrySleep(ctx, progressReporter) {
						return errCancel
					}
					continue
				}
				return err
			}
		}
		if err := os.Rename(partPath, dstPath); err != nil {
			cancel()
			return err
		}
		if err := os.Remove(statePathFor(dstPath)); err != nil && !os.IsNotExist(err) {
			cancel()
			return err
		}
		if progressReporter != nil {
			progressReporter.MarkFileAsDone(basePath)
		}
		cancel()
		return nil
	}

	// The loop only exits here when every attempt was consumed without a
	// completed file; that is a failure, never a success.
	return fmt.Errorf("download failed after %d attempts: %s", maxRetries, downloadURL)
}

func downloadFile(progressReporter ProgressReporter, client *http.Client, downloadURL, dstPath string, doRetries bool) error {
	return downloadFileWithOptions(context.Background(), progressReporter, client, downloadURL, dstPath, downloadOptions{
		DoRetries:   doRetries,
		AllowResume: true,
		UserAgent:   "WiiUDownloader",
	})
}

// ensureTitleTicket fetches a title's ticket, falling back to a generated one
// when the CDN has none and the title's key type is known.
func ensureTitleTicket(progressReporter ProgressReporter, client *http.Client, baseURL, tikPath string, tmd *TMD, tid uint64, titleID string, tEntry TitleEntry) error {
	err := downloadFileWithOptions(context.Background(), progressReporter, client, fmt.Sprintf("%s/%s", baseURL, "cetk"), tikPath, downloadOptions{
		DoRetries:   false,
		AllowResume: true,
		UserAgent:   "WiiUDownloader",
		Validate: func(path string) error {
			return validateTicketFile(path, tmd.TitleID, tmd.TitleVersion)
		},
	})
	if err == nil {
		return nil
	}
	if isCancelled(progressReporter) || err == errCancel {
		return err
	}
	titleKeyType := uint8(TITLE_KEY_mypass)
	if tEntry.TitleID == tid {
		titleKeyType = tEntry.Key
	}
	titleKey, generateErr := GenerateKeyWithType(titleID, titleKeyType)
	if generateErr != nil {
		return generateErr
	}
	return GenerateTicket(tikPath, tmd.TitleID, titleKey, tmd.TitleVersion)
}

func contentIDSet(ids []uint32) map[uint32]struct{} {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[uint32]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

func DownloadTitle(titleID, outputDirectory string, version int, doDecryption bool, progressReporter ProgressReporter, deleteEncryptedContents bool, client *http.Client, decryptOutputDir string) error {
	return DownloadTitleContents(titleID, outputDirectory, version, nil, doDecryption, progressReporter, deleteEncryptedContents, client, decryptOutputDir)
}

// DownloadTitleContents downloads a title, optionally restricted to the given
// content IDs (nil or empty means every content listed in the TMD). A partial
// download cannot be decrypted, so doDecryption only applies when no filter is
// set.
func DownloadTitleContents(titleID, outputDirectory string, version int, contentIDs []uint32, doDecryption bool, progressReporter ProgressReporter, deleteEncryptedContents bool, client *http.Client, decryptOutputDir string) error {
	err := downloadTitleContents(titleID, outputDirectory, version, contentIDs, doDecryption, progressReporter, deleteEncryptedContents, client, decryptOutputDir)
	if err == context.Canceled && !isCancelled(progressReporter) {
		// A bare context.Canceled also escapes when the stall watchdog
		// aborts a transfer or the worker group's context dies with the
		// first failure, neither of which is the user cancelling. Callers
		// have historically read a bare context.Canceled as "finished",
		// which reported incomplete titles as successfully downloaded,
		// so translate it into the failure it actually is. A real user
		// cancellation never reaches this point as context.Canceled: it
		// is reported through errCancel and handled inside.
		return fmt.Errorf("download stopped before it finished: %w", err)
	}
	return err
}

func downloadTitleContents(titleID, outputDirectory string, version int, contentIDs []uint32, doDecryption bool, progressReporter ProgressReporter, deleteEncryptedContents bool, client *http.Client, decryptOutputDir string) error {
	tid, err := strconv.ParseUint(titleID, 16, 64)
	if err != nil {
		return err
	}
	tEntry := GetTitleEntryFromTid(tid)

	if progressReporter != nil {
		progressReporter.ResetTotals()
		name := tEntry.Name
		if name == "" {
			name = titleID
		}
		progressReporter.SetGameTitle(name)
	}
	if !waitUntilResumed(progressReporter) {
		return nil
	}

	outputDir := strings.TrimRight(outputDirectory, "/\\")
	baseURL := fmt.Sprintf("http://ccs.cdn.c.shop.nintendowifi.net/ccs/download/%s", titleID)

	if err := os.MkdirAll(outputDir, downloadStateDirPerm); err != nil {
		return err
	}

	tmdPath := filepath.Join(outputDir, "title.tmd")
	tmdURL := fmt.Sprintf("%s/tmd", baseURL)
	if version >= 0 {
		tmdURL = fmt.Sprintf("%s/tmd.%d", baseURL, version)
	}
	if err := downloadFileWithOptions(context.Background(), progressReporter, client, tmdURL, tmdPath, downloadOptions{
		DoRetries:   true,
		AllowResume: true,
		UserAgent:   "WiiUDownloader",
		Validate: func(path string) error {
			return validateTMDFile(path, tid)
		},
	}); err != nil {
		if isCancelled(progressReporter) || err == errCancel {
			return nil
		}
		return err
	}

	tmdData, err := os.ReadFile(tmdPath)
	if err != nil {
		return err
	}

	tmd, err := ParseTMD(tmdData)
	if err != nil {
		return err
	}

	selected := contentIDSet(contentIDs)

	tikPath := filepath.Join(outputDir, "title.tik")
	if err := ensureTitleTicket(progressReporter, client, baseURL, tikPath, tmd, tid, titleID, tEntry); err != nil {
		if isCancelled(progressReporter) || err == errCancel {
			return nil
		}
		return err
	}

	titleCipher, err := newTitleCipher(tikPath, tmd)
	if err != nil {
		return err
	}

	titleSize := tmd.calculateTotalSize(selected)

	if progressReporter != nil {
		progressReporter.SetDownloadSize(int64(titleSize))
	}

	if err := GenerateCert(tmd, filepath.Join(outputDir, "title.cert"), progressReporter, client); err != nil {
		if isCancelled(progressReporter) || err == errCancel {
			return nil
		}
		return err
	}

	g, ctx := errgroup.WithContext(context.Background())
	g.SetLimit(maxConcurrentDownloads)
	if progressReporter != nil {
		progressReporter.SetStartTime(time.Now())
	}

	contents := tmd.Contents
	if selected != nil {
		contents = make([]Content, 0, len(selected))
		for _, content := range tmd.Contents {
			if _, ok := selected[content.ID]; ok {
				contents = append(contents, content)
			}
		}
	}

	// A TMD listing the same content ID twice would put two downloads on
	// the same .app/.part files at once, corrupting both. Real TMDs have
	// unique IDs; keep the first entry and drop repeats.
	seenIDs := make(map[uint32]struct{}, len(contents))
	uniqueContents := make([]Content, 0, len(contents))
	for _, content := range contents {
		if _, dup := seenIDs[content.ID]; dup {
			continue
		}
		seenIDs[content.ID] = struct{}{}
		uniqueContents = append(uniqueContents, content)
	}
	contents = uniqueContents

	for i := range contents {
		content := contents[i]
		g.Go(func() error {
			if !waitUntilResumed(progressReporter) {
				return errCancel
			}
			var h3Path string
			if content.Type&CONTENT_TYPE_HASHED == CONTENT_TYPE_HASHED {
				h3Path = filepath.Join(outputDir, fmt.Sprintf("%08X.h3", content.ID))
				if err := downloadFileWithOptions(ctx, progressReporter, client, fmt.Sprintf("%s/%08X.h3", baseURL, content.ID), h3Path, downloadOptions{
					ExpectedSize: expectedH3DownloadSize(content),
					DoRetries:    true,
					AllowResume:  true,
					UserAgent:    "WiiUDownloader",
					Validate: func(path string) error {
						return verifyH3File(path, content)
					},
				}); err != nil {
					if isCancelled(progressReporter) {
						return errCancel
					}
					return err
				}
			}

			filePath := filepath.Join(outputDir, fmt.Sprintf("%08X.app", content.ID))
			if err := downloadFileWithOptions(ctx, progressReporter, client, fmt.Sprintf("%s/%08X", baseURL, content.ID), filePath, downloadOptions{
				ExpectedSize: expectedContentDownloadSize(content),
				DoRetries:    true,
				AllowResume:  true,
				UserAgent:    "WiiUDownloader",
				Validate: func(path string) error {
					return verifyContentFile(path, h3Path, content, titleCipher)
				},
			}); err != nil {
				if isCancelled(progressReporter) {
					return errCancel
				}
				return err
			}
			if isCancelled(progressReporter) {
				return errCancel
			}
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		// A cancellation the user asked for ends the title quietly; an
		// errCancel that arrives without a cancelled reporter is a real
		// failure and must not be reported as a successful download.
		if err == errCancel && isCancelled(progressReporter) {
			return nil
		}
		return err
	}

	// Decryption needs every content in the TMD, so a partial download skips it.
	if doDecryption && selected == nil && !isCancelled(progressReporter) {
		decryptOut := ""
		if decryptOutputDir != "" {
			decryptOut = filepath.Join(decryptOutputDir, filepath.Base(outputDir))
		}
		if err := DecryptContents(outputDir, progressReporter, deleteEncryptedContents, decryptOut); err != nil {
			return err
		}
	}

	return nil
}