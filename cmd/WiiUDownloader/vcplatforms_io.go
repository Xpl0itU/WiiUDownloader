package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"

	wiiudownloader "github.com/Xpl0itU/WiiUDownloader"
)

// The Virtual Console platform table mirrors the title database's
// arrangement (see titledb.go): a built-in table may be compiled in via
// the generated vcplatforms_data.go, and a user-supplied
// vcplatforms.json in the config directory overrides it per title at
// startup. Neither is required for the app to build or run.
const VC_PLATFORM_FILENAME = "vcplatforms.json"

func parseImportVCArg(args []string) (path string, matched bool, err error) {
	if len(args) == 0 {
		return "", false, nil
	}
	if args[0] == "--import-vc" {
		if len(args) != 2 || args[1] == "" {
			return "", true, fmt.Errorf("usage: WiiUDownloader --import-vc <path|->")
		}
		return args[1], true, nil
	}
	if val, ok := strings.CutPrefix(args[0], "--import-vc="); ok {
		if len(args) != 1 || val == "" {
			return "", true, fmt.Errorf("usage: WiiUDownloader --import-vc <path|->")
		}
		return val, true, nil
	}
	return "", false, nil
}

func vcPlatformPath() (string, error) {
	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDirPath(userConfigDir), VC_PLATFORM_FILENAME), nil
}

func loadVCPlatforms() error {
	path, err := vcPlatformPath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	entries, err := wiiudownloader.ParseVCPlatformJSON(data)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	wiiudownloader.SetVCPlatformTable(entries)
	log.Printf("Loaded %d VC platform entries from %s", len(entries), path)
	return nil
}

func importVCPlatforms(inputPath string) error {
	var src []byte
	var err error
	if inputPath == "-" {
		src, err = io.ReadAll(os.Stdin)
	} else {
		src, err = os.ReadFile(inputPath)
	}
	if err != nil {
		return err
	}

	entries, err := wiiudownloader.ParseVCPlatformJSON(src)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("no VC platform entries found in input")
	}

	outPath, err := vcPlatformPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), CONFIG_DIR_PERM); err != nil {
		return err
	}

	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, src, CONFIG_FILE_PERM); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	fmt.Printf("Imported %d VC platform entries to %s\n", len(entries), outPath)
	return nil
}
