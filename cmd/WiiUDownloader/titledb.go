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
	"strings"

	wiiudownloader "github.com/Xpl0itU/WiiUDownloader"
)

const TITLE_DB_FILENAME = "titles.json"

func parseImportDBArg(args []string) (path string, matched bool, err error) {
	if len(args) == 0 {
		return "", false, nil
	}
	if args[0] == "--import-db" {
		if len(args) != 2 || args[1] == "" {
			return "", true, fmt.Errorf("usage: WiiUDownloader --import-db <path|->")
		}
		return args[1], true, nil
	}
	if val, ok := strings.CutPrefix(args[0], "--import-db="); ok {
		if len(args) != 1 || val == "" {
			return "", true, fmt.Errorf("usage: WiiUDownloader --import-db <path|->")
		}
		return val, true, nil
	}
	return "", false, nil
}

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
	var parseErr error
	ast.Inspect(file, func(n ast.Node) bool {
		if parseErr != nil {
			return false
		}
		compLit, ok := n.(*ast.CompositeLit)
		if !ok || !isTitleEntrySliceLit(compLit) {
			return true
		}
		for i, elt := range compLit.Elts {
			rowLit, ok := elt.(*ast.CompositeLit)
			if !ok {
				parseErr = fmt.Errorf("title entry %d: expected struct literal, got %T", i, elt)
				return false
			}
			entry, err := parseTitleEntryLit(rowLit)
			if err != nil {
				parseErr = fmt.Errorf("title entry %d: %w", i, err)
				return false
			}
			entries = append(entries, entry)
		}
		return false
	})
	if parseErr != nil {
		return nil, parseErr
	}
	return entries, nil
}

func isTitleEntrySliceLit(lit *ast.CompositeLit) bool {
	arr, ok := lit.Type.(*ast.ArrayType)
	if !ok || arr.Len != nil {
		return false
	}
	switch elt := arr.Elt.(type) {
	case *ast.Ident:
		return elt.Name == "TitleEntry"
	case *ast.SelectorExpr:
		return elt.Sel.Name == "TitleEntry"
	default:
		return false
	}
}

func parseTitleEntryLit(lit *ast.CompositeLit) (wiiudownloader.TitleEntry, error) {
	var entry wiiudownloader.TitleEntry
	if len(lit.Elts) == 0 {
		return entry, fmt.Errorf("empty struct literal")
	}
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return entry, fmt.Errorf("expected key-value field, got %T", elt)
		}
		key, ok := kv.Key.(*ast.Ident)
		if !ok {
			return entry, fmt.Errorf("expected identifier key, got %T", kv.Key)
		}
		if key.Name == "Version" {
			v, err := parseSignedIntLit(kv.Value)
			if err != nil {
				return entry, fmt.Errorf("field Version: %w", err)
			}
			entry.Version = v
			continue
		}
		valLit, ok := kv.Value.(*ast.BasicLit)
		if !ok {
			return entry, fmt.Errorf("field %s: expected literal, got %T", key.Name, kv.Value)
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
		default:
			return entry, fmt.Errorf("unknown field %q", key.Name)
		}
	}
	if entry.TitleID == 0 {
		return entry, fmt.Errorf("missing TitleID")
	}
	if entry.Name == "" {
		return entry, fmt.Errorf("title 0x%016x missing Name", entry.TitleID)
	}
	return entry, nil
}

func parseSignedIntLit(expr ast.Expr) (int, error) {
	raw := ""
	switch e := expr.(type) {
	case *ast.BasicLit:
		raw = e.Value
	case *ast.UnaryExpr:
		if e.Op != token.SUB && e.Op != token.ADD {
			return 0, fmt.Errorf("expected +/- integer literal, got %v", e.Op)
		}
		lit, ok := e.X.(*ast.BasicLit)
		if !ok {
			return 0, fmt.Errorf("expected integer literal, got %T", e.X)
		}
		raw = e.Op.String() + lit.Value
	default:
		return 0, fmt.Errorf("expected integer literal, got %T", expr)
	}
	v, err := strconv.ParseInt(raw, 0, 0)
	if err != nil {
		return 0, err
	}
	return int(v), nil
}
