package config

import "testing"

func TestParseFlavor(t *testing.T) {
	cases := []struct {
		version string
		want    Flavor
		major   int
		ob      bool
	}{
		{"5.7.25-OceanBase_CE-v3.2.3", FlavorOceanBase3, 3, true},
		{"5.7.25-OceanBase-v3.2.3", FlavorOceanBase3, 3, true},
		{"5.7.25-OceanBase_CE-v3.2.4", FlavorOceanBase3, 3, true},
		{"5.7.25-OceanBase_CE-v4.2.1", FlavorOceanBase4, 4, true},
		{"5.7.25-OceanBase_CE-v4.4.2.1", FlavorOceanBase4, 4, true},
		{"5.7.25-OceanBase-v4.0.0", FlavorOceanBase4, 4, true},
		{"5.7.25-OceanBase_CE", FlavorOceanBase4, 4, true}, // unparsed major falls back to 4.x
		{"", FlavorMySQL, 0, false},
		{"8.0.46", FlavorMySQL, 0, false},
		{"10.11.6-MariaDB", FlavorMySQL, 0, false},
	}
	for _, tc := range cases {
		got := ParseFlavor(tc.version)
		if got != tc.want || got.Major() != tc.major || got.IsOceanBase() != tc.ob {
			t.Errorf("ParseFlavor(%q) = %d (major=%d, isOB=%v), want %d (major=%d, isOB=%v)",
				tc.version, got, got.Major(), got.IsOceanBase(), tc.want, tc.major, tc.ob)
		}
	}
}
