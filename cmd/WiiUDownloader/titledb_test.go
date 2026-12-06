package main

import (
	"reflect"
	"testing"

	wiiudownloader "github.com/Xpl0itU/WiiUDownloader"
)

func TestParseImportDBArg(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantPath    string
		wantMatched bool
		wantErr     bool
	}{
		{name: "no args", args: nil, wantMatched: false},
		{name: "other flag", args: []string{"--version"}, wantMatched: false},
		{name: "separate path", args: []string{"--import-db", "/tmp/db.go"}, wantPath: "/tmp/db.go", wantMatched: true},
		{name: "separate stdin", args: []string{"--import-db", "-"}, wantPath: "-", wantMatched: true},
		{name: "equals path", args: []string{"--import-db=/tmp/db.go"}, wantPath: "/tmp/db.go", wantMatched: true},
		{name: "equals stdin", args: []string{"--import-db=-"}, wantPath: "-", wantMatched: true},
		{name: "missing path", args: []string{"--import-db"}, wantMatched: true, wantErr: true},
		{name: "empty separate path", args: []string{"--import-db", ""}, wantMatched: true, wantErr: true},
		{name: "empty equals path", args: []string{"--import-db="}, wantMatched: true, wantErr: true},
		{name: "extra arg separate", args: []string{"--import-db", "a.go", "b.go"}, wantMatched: true, wantErr: true},
		{name: "extra arg equals", args: []string{"--import-db=a.go", "b.go"}, wantMatched: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, matched, err := parseImportDBArg(tc.args)
			if matched != tc.wantMatched {
				t.Fatalf("matched = %v, want %v", matched, tc.wantMatched)
			}
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if path != tc.wantPath {
				t.Fatalf("path = %q, want %q", path, tc.wantPath)
			}
		})
	}
}

func TestParseTitleDBGoValid(t *testing.T) {
	rawDB := `package wiiudownloader
type TitleEntry struct {
	Name string
	TitleID uint64
	Region uint8
	Key uint8
	Category uint8
}
var unrelated = []OtherStruct{{Foo: "bar"}}
var titleEntry = []TitleEntry{
	{Name: "1001 Spikes", TitleID: 0x5000010176B00, Region: 2, Key: 0, Category: 0},
	{Name: "Mario Kart 8", TitleID: 0x500001010EC00, Region: 4, Key: 0, Category: 0, Version: -1},
	{Name: "Update", TitleID: 0x5000E1010EC00, Region: 2, Key: 1, Category: 1, Version: 64},
}
`
	want := []wiiudownloader.TitleEntry{
		{Name: "1001 Spikes", TitleID: 0x5000010176B00, Region: 2, Key: 0, Category: 0, Version: 0},
		{Name: "Mario Kart 8", TitleID: 0x500001010EC00, Region: 4, Key: 0, Category: 0, Version: -1},
		{Name: "Update", TitleID: 0x5000E1010EC00, Region: 2, Key: 1, Category: 1, Version: 64},
	}

	got, err := parseTitleDBGo([]byte(rawDB))
	if err != nil {
		t.Fatalf("parseTitleDBGo(raw) failed: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}

	initDB := `package wiiudownloader
func init() {
	TitleDatabase = []TitleEntry{
		{Name: "1001 Spikes", TitleID: 0x5000010176B00, Region: 2, Key: 0, Category: 0},
	}
}
`
	gotInit, err := parseTitleDBGo([]byte(initDB))
	if err != nil {
		t.Fatalf("parseTitleDBGo(init) failed: %v", err)
	}
	if len(gotInit) != 1 || gotInit[0] != want[0] {
		t.Fatalf("got %+v, want [%+v]", gotInit, want[0])
	}
}

func TestParseTitleDBGoRejectsInvalid(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{
			name: "positional struct",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{"Game", 0x5000010176B00, 2, 0, 0}}`,
		},
		{
			name: "symbolic constant",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{Name: "Game", TitleID: 0x5000010176B00, Region: MCP_REGION_USA}}`,
		},
		{
			name: "unknown field",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{Name: "Game", TitleID: 0x5000010176B00, Extra: 1}}`,
		},
		{
			name: "missing TitleID",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{Name: "Game", Region: 2}}`,
		},
		{
			name: "missing Name",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{TitleID: 0x5000010176B00, Region: 2}}`,
		},
		{
			name: "empty struct",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{}}`,
		},
		{
			name: "region overflow",
			src:  `package wiiudownloader; var titleEntry = []TitleEntry{{Name: "Game", TitleID: 0x5000010176B00, Region: 999}}`,
		},
		{
			name: "syntax error",
			src:  `not go code`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseTitleDBGo([]byte(tc.src)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
