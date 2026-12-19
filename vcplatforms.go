package wiiudownloader

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// VCPlatform is the original console of a Virtual Console release.
// The zero value means "not a VC title" (a native Wii U title).
type VCPlatform uint8

const (
	VCPlatformNone VCPlatform = iota
	VCPlatformNES
	VCPlatformSNES
	VCPlatformN64
	VCPlatformGBA
	VCPlatformDS
	VCPlatformWii
	VCPlatformPCEngine
	VCPlatformMSX
)

func (p VCPlatform) String() string {
	switch p {
	case VCPlatformNES:
		return "NES"
	case VCPlatformSNES:
		return "SNES"
	case VCPlatformN64:
		return "N64"
	case VCPlatformGBA:
		return "GBA"
	case VCPlatformDS:
		return "Nintendo DS"
	case VCPlatformWii:
		return "Wii"
	case VCPlatformPCEngine:
		return "PC Engine"
	case VCPlatformMSX:
		return "MSX"
	}
	return ""
}

// VCPlatformFromName parses a platform name as produced by String()
// (case-insensitive; "DS" is accepted for "Nintendo DS").
func VCPlatformFromName(name string) (VCPlatform, bool) {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "NES":
		return VCPlatformNES, true
	case "SNES":
		return VCPlatformSNES, true
	case "N64":
		return VCPlatformN64, true
	case "GBA":
		return VCPlatformGBA, true
	case "NINTENDO DS", "DS", "NDS":
		return VCPlatformDS, true
	case "WII":
		return VCPlatformWii, true
	case "PC ENGINE", "PCE", "TG16":
		return VCPlatformPCEngine, true
	case "MSX":
		return VCPlatformMSX, true
	}
	return VCPlatformNone, false
}

// vcPlatformByTitleID is the built-in Virtual Console table. It is
// populated by the generated vcplatforms_data.go when that file is part
// of the build, and by SetVCPlatformTable at runtime. Builds without
// the generated file compile and run with an empty table: every title
// simply reports as native Wii U.
var vcPlatformByTitleID map[uint64]VCPlatform

// SetVCPlatformTable merges entries over the current table, per title
// ID. It is how a user-supplied vcplatforms.json customises or replaces
// the built-in data at runtime.
func SetVCPlatformTable(entries map[uint64]VCPlatform) {
	if vcPlatformByTitleID == nil {
		vcPlatformByTitleID = make(map[uint64]VCPlatform, len(entries))
	}
	for tid, platform := range entries {
		vcPlatformByTitleID[tid] = platform
	}
}

// ParseVCPlatformJSON parses the user-facing table format: a JSON
// object mapping 16-hex-digit title IDs to platform names, e.g.
// {"0005000010199500": "N64"}.
func ParseVCPlatformJSON(data []byte) (map[uint64]VCPlatform, error) {
	var raw map[string]string
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	entries := make(map[uint64]VCPlatform, len(raw))
	for key, name := range raw {
		tid, err := strconv.ParseUint(key, 16, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid title ID %q: %w", key, err)
		}
		platform, ok := VCPlatformFromName(name)
		if !ok {
			return nil, fmt.Errorf("title %s: unknown platform %q", key, name)
		}
		entries[tid] = platform
	}
	return entries, nil
}

// VCPlatformForTitle returns the Virtual Console platform of a title, or
// VCPlatformNone for native Wii U titles. Updates and DLC resolve through
// their base game: only the high word of the title ID differs.
func VCPlatformForTitle(titleID uint64) VCPlatform {
	base := (titleID & 0xFFFFFFFF) | (uint64(TID_HIGH_GAME) << 32)
	return vcPlatformByTitleID[base]
}

// vcProductCodePrefixes maps the first two letters of a product code's
// game code (WUP-N-XXXX) to a platform. It mirrors the table derived by
// scripts/grab_vc_platforms.py from the WiiUBrew database, where it
// agreed with every explicit "Virtual Console (...)" note. Kept so a
// product code alone (e.g. from a downloaded title's metadata) can be
// classified and used to cross-check the generated table.
var vcProductCodePrefixes = map[string]VCPlatform{
	"FA": VCPlatformNES, "FB": VCPlatformNES, "FC": VCPlatformNES,
	"FD": VCPlatformNES, "FE": VCPlatformNES, "FH": VCPlatformNES,
	"JA": VCPlatformSNES, "JB": VCPlatformSNES, "JC": VCPlatformSNES,
	"JD": VCPlatformSNES, "JE": VCPlatformSNES, "JL": VCPlatformSNES,
	"NA": VCPlatformN64,
	"PA": VCPlatformGBA, "PB": VCPlatformGBA, "PC": VCPlatformGBA,
	"PD": VCPlatformGBA,
	"PN": VCPlatformPCEngine, "PP": VCPlatformPCEngine,
	"DA": VCPlatformDS,
	"VA": VCPlatformWii, "VB": VCPlatformWii,
	"MN": VCPlatformMSX,
}

// VCPlatformFromProductCode classifies a product code such as
// "WUP-N-NABE" (Super Mario 64 -> N64). Returns VCPlatformNone for
// native Wii U codes (WUP-?-A???) and anything unrecognised.
func VCPlatformFromProductCode(productCode string) VCPlatform {
	parts := strings.Split(strings.TrimSpace(productCode), "-")
	if len(parts) != 3 || len(parts[2]) < 2 {
		return VCPlatformNone
	}
	return vcProductCodePrefixes[parts[2][:2]]
}
