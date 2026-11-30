package service

import (
	"fmt"
	"testing"

	"PPI/internal/model"
)

func TestCanonicalRoleName(t *testing.T) {
	cases := map[string]string{
		"KEPALA":      "KEPALA",
		"kepala":      "KEPALA",
		"ATASAN_PPI":  "KEPALA",
		"KEPALA_PPI":  "KEPALA",
		"ANGGOTA_PPI": "ANGGOTA",
		" anggota ":   "ANGGOTA",
		"SUPER_ADMIN": "SUPER_ADMIN",
	}

	for input, want := range cases {
		if got := canonicalRoleName(input); got != want {
			t.Fatalf("canonicalRoleName(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestNormalizeUserStatus(t *testing.T) {
	cases := map[string]string{
		"ACTIVE":     "ACTIVE",
		"active":     "ACTIVE",
		"INACTIVE":   "INACTIVE",
		" inactive ": "INACTIVE",
		"":           "",
		"DRAFT":      "",
	}

	for input, want := range cases {
		if got := normalizeUserStatus(input); got != want {
			t.Fatalf("normalizeUserStatus(%q) = %q, want %q", input, got, want)
		}
	}
}

// seededRooms mirrors mockoon/seed.json room names in ID order.
var seededRooms = []model.Room{
	{ID: 1, Name: "Pav. Rengganis"},
	{ID: 2, Name: "Pav. Anggrek"},
	{ID: 3, Name: "Pav. Bougenville"},
	{ID: 4, Name: "Pav. Seroja"},
	{ID: 5, Name: "Pav. Melati"},
	{ID: 6, Name: "Pav. Seruni"},
	{ID: 7, Name: "Pav. Teratai"},
	{ID: 8, Name: "ICCU"},
	{ID: 9, Name: "Poli RJ"},
	{ID: 10, Name: "Pav. Dahlia"},
	{ID: 11, Name: "Kemoterapi"},
	{ID: 12, Name: "IBS"},
	{ID: 13, Name: "Pav. Mawar"},
	{ID: 14, Name: "Hemodialisa"},
	{ID: 15, Name: "ICU"},
	{ID: 16, Name: "IGD"},
	{ID: 17, Name: "Pav. Krissan"},
	{ID: 18, Name: "Pav. Camelia"},
	{ID: 19, Name: "Pav. Lavender"},
}

func TestRoomLoginAliases(t *testing.T) {
	cases := map[string][]string{
		"Pav. Dahlia":      {"pav dahlia", "dahlia"},
		"Pav. Rengganis":   {"pav rengganis", "rengganis"},
		"Poli RJ":          {"poli rj", "poli"},
		"IGD":              {"igd"},
		"ICU":              {"icu"},
		"ICCU":             {"iccu"},
		"Kemoterapi":       {"kemoterapi"},
		"Hemodialisa":      {"hemodialisa"},
		"Pav. Bougenville": {"pav bougenville", "bougenville"},
	}

	for roomName, want := range cases {
		got := roomLoginAliases(roomName)

		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("roomLoginAliases(%q) = %v, want %v", roomName, got, want)
		}
	}
}

func TestMatchRoomLogin(t *testing.T) {
	matches := map[string]int64{
		"dahlia":      10,
		"DAHLIA":      10,
		"Pav. Dahlia": 10,
		"pav dahlia":  10,
		"  dahlia  ":  10,
		"poli":        9,
		"poli rj":     9,
		"Poli RJ":     9,
		"igd":         16,
		"icu":         15,
		"iccu":        8,
		"kemoterapi":  11,
		"hemodialisa": 14,
		"krissan":     17,
		"lavender":    19,
		"bougenville": 3,
	}

	for identifier, wantID := range matches {
		room := matchRoomLogin(seededRooms, identifier)
		if room == nil {
			t.Fatalf("matchRoomLogin(%q) = nil, want room %d", identifier, wantID)
		}
		if room.ID != wantID {
			t.Fatalf("matchRoomLogin(%q) = room %d, want room %d", identifier, room.ID, wantID)
		}
	}

	nonMatches := []string{"", "   ", "superadmin@ppi.local", "dahliaa", "pav", "ruang"}

	for _, identifier := range nonMatches {
		if room := matchRoomLogin(seededRooms, identifier); room != nil {
			t.Fatalf("matchRoomLogin(%q) = room %d, want nil", identifier, room.ID)
		}
	}
}

// Each room alias must resolve to exactly one room.
func TestRoomLoginAliasesAreUnambiguous(t *testing.T) {
	owners := map[string]int64{}

	for _, room := range seededRooms {
		aliases := roomLoginAliases(room.Name)
		if len(aliases) == 0 {
			t.Fatalf("room %d (%q) has no login aliases", room.ID, room.Name)
		}

		for _, alias := range aliases {
			if owner, taken := owners[alias]; taken && owner != room.ID {
				t.Fatalf("alias %q is shared by rooms %d and %d", alias, owner, room.ID)
			}
			owners[alias] = room.ID
		}
	}

	for alias, wantID := range owners {
		room := matchRoomLogin(seededRooms, alias)
		if room == nil || room.ID != wantID {
			t.Fatalf("alias %q must resolve to room %d", alias, wantID)
		}
	}
}
