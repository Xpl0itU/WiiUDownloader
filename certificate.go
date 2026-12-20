package wiiudownloader

import (
	"fmt"
	"net/http"
	"os"
	"sync"
)

var (
	cetkMu   sync.Mutex
	cetkData []byte
)

const (
	// Embedded certificate chain starts at this range inside the downloaded cetk.
	CETK_CERT_START_OFFSET = 0x350
	CETK_CERT_SIZE         = 0x300
)

func getDefaultCert(progressReporter ProgressReporter, client *http.Client) ([]byte, error) {
	cetkMu.Lock()
	defer cetkMu.Unlock()
	if hasCetkCertData(cetkData) {
		return cetkData[CETK_CERT_START_OFFSET : CETK_CERT_START_OFFSET+CETK_CERT_SIZE], nil
	}
	// Download to a unique temp path, never a fixed one: a leftover or
	// planted file at a predictable $TMPDIR/cetk was read back and sliced
	// into generated certs with only a length check. The placeholder file
	// CreateTemp makes is removed again before the download, because an
	// existing empty file would be mistaken for a completed download.
	tmpFile, err := os.CreateTemp("", "cetk-*")
	if err != nil {
		return nil, err
	}
	cetkPath := tmpFile.Name()
	tmpFile.Close()
	os.Remove(cetkPath)
	defer os.Remove(cetkPath)

	if err := downloadFile(progressReporter, client, "http://ccs.cdn.c.shop.nintendowifi.net/ccs/download/000500101000400a/cetk", cetkPath, true); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(cetkPath)
	if err != nil {
		return nil, err
	}

	if hasCetkCertData(data) {
		cetkData = data
		return cetkData[CETK_CERT_START_OFFSET : CETK_CERT_START_OFFSET+CETK_CERT_SIZE], nil
	}
	return nil, fmt.Errorf("failed to download OSv10 cetk, length: %d", len(data))
}

func GenerateCert(tmd *TMD, outputPath string, progressReporter ProgressReporter, client *http.Client) (err error) {
	cert, err := os.Create(outputPath)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := cert.Close(); err == nil {
			err = closeErr
		}
	}()

	if _, err := cert.Write(tmd.Certificate1); err != nil {
		return err
	}

	if _, err := cert.Write(tmd.Certificate2); err != nil {
		return err
	}

	defaultCert, err := getDefaultCert(progressReporter, client)
	if err != nil {
		return err
	}

	if _, err := cert.Write(defaultCert); err != nil {
		return err
	}
	return nil
}

func hasCetkCertData(data []byte) bool {
	if len(data) < CETK_CERT_START_OFFSET+CETK_CERT_SIZE {
		return false
	}
	// Both the ticket and the embedded certificate start with a Wii
	// signature type (0x00010000-0x00010005). Length alone accepted any
	// file long enough.
	return isWiiSigType(data) && isWiiSigType(data[CETK_CERT_START_OFFSET:])
}

func isWiiSigType(b []byte) bool {
	return len(b) >= 4 && b[0] == 0x00 && b[1] == 0x01 && b[2] == 0x00 && b[3] <= 0x05
}
