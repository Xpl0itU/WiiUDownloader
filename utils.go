package wiiudownloader

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// doDeleteEncryptedContents removes the encrypted files of the title the
// TMD describes: its own contents and its title.tmd/.tik/.cert. It used to
// delete every .app and .h3 in the folder by extension, which destroyed
// other titles' files whenever a folder was shared.
func doDeleteEncryptedContents(path string, tmd *TMD) error {
	names := []string{"title.tmd", "title.tik", "title.cert"}
	for _, content := range tmd.Contents {
		names = append(names, content.CIDStr+".app", content.CIDStr+".h3")
	}
	for _, name := range names {
		if err := os.Remove(filepath.Join(path, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// FetchTitleTMD downloads and parses a title's TMD, which lists the contents a
// download would fetch. version < 0 selects the latest version.
func FetchTitleTMD(titleID uint64, version int, client *http.Client) (*TMD, error) {
	baseURL := fmt.Sprintf("http://ccs.cdn.c.shop.nintendowifi.net/ccs/download/%016x", titleID)
	tmdURL := fmt.Sprintf("%s/tmd", baseURL)
	if version >= 0 {
		tmdURL = fmt.Sprintf("%s/tmd.%d", baseURL, version)
	}

	resp, err := client.Get(tmdURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to fetch TMD: status %d", resp.StatusCode)
	}

	tmdData, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read TMD data: %w", err)
	}

	tmd, err := ParseTMD(tmdData)
	if err != nil {
		return nil, fmt.Errorf("failed to parse TMD: %w", err)
	}

	return tmd, nil
}

func FetchTMDSize(titleID uint64, version int, client *http.Client) (uint64, error) {
	tmd, err := FetchTitleTMD(titleID, version, client)
	if err != nil {
		return 0, err
	}
	return tmd.CalculateTotalSize(), nil
}
