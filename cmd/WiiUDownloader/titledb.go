package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"

	wiiudownloader "github.com/Xpl0itU/WiiUDownloader"
)

const TITLE_DB_FILENAME = "titles.json"

func titleDatabasePath() (string, error) {
	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDirPath(userConfigDir), TITLE_DB_FILENAME), nil
}

func loadTitleDatabase() error {
	path, err := titleDatabasePath()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var entries []wiiudownloader.TitleEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	wiiudownloader.SetTitleDatabase(entries)
	log.Printf("Loaded %d titles from %s", len(entries), path)
	return nil
}

func importTitleDatabase(inputPath string) error {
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

	entries, err := parseTitleDBGo(src)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("no title entries found in input")
	}

	outPath, err := titleDatabasePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), CONFIG_DIR_PERM); err != nil {
		return err
	}

	encoded, err := json.Marshal(entries)
	if err != nil {
		return err
	}

	tmpPath := outPath + ".tmp"
	if err := os.WriteFile(tmpPath, encoded, CONFIG_FILE_PERM); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	fmt.Printf("Imported %d titles to %s\n", len(entries), outPath)
	return nil
}

func parseTitleDBGo(src []byte) ([]wiiudownloader.TitleEntry, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "db.go", src, 0)
	if err != nil {
		return nil, err
	}

	var entries []wiiudownloader.TitleEntry
	for _, decl := range file.Decls {
		genDecl, ok := decl.(*ast.GenDecl)
		if !ok || genDecl.Tok != token.VAR {
			continue
		}
		for _, spec := range genDecl.Specs {
			valSpec, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, val := range valSpec.Values {
				compLit, ok := val.(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, elt := range compLit.Elts {
					rowLit, ok := elt.(*ast.CompositeLit)
					if !ok {
						continue
					}
					entry, err := parseTitleEntryLit(rowLit)
					if err != nil {
						return nil, err
					}
					entries = append(entries, entry)
				}
			}
		}
	}
	return entries, nil
}

func parseTitleEntryLit(lit *ast.CompositeLit) (wiiudownloader.TitleEntry, error) {
	var entry wiiudownloader.TitleEntry
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			continue
		}
		valLit, ok := kv.Value.(*ast.BasicLit)
		if !ok {
			continue
		}
		switch key.Name {
		case "Name":
			s, err := strconv.Unquote(valLit.Value)
			if err != nil {
				return entry, err
			}
			entry.Name = s
		case "TitleID":
			v, err := strconv.ParseUint(valLit.Value, 0, 64)
			if err != nil {
				return entry, err
			}
			entry.TitleID = v
		case "Region":
			v, err := strconv.ParseUint(valLit.Value, 0, 8)
			if err != nil {
				return entry, err
			}
			entry.Region = uint8(v)
		case "Key":
			v, err := strconv.ParseUint(valLit.Value, 0, 8)
			if err != nil {
				return entry, err
			}
			entry.Key = uint8(v)
		case "Category":
			v, err := strconv.ParseUint(valLit.Value, 0, 8)
			if err != nil {
				return entry, err
			}
			entry.Category = uint8(v)
		case "Version":
			v, err := strconv.ParseInt(valLit.Value, 0, 64)
			if err != nil {
				return entry, err
			}
			entry.Version = int(v)
		}
	}
	return entry, nil
}
