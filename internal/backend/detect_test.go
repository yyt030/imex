package backend

import "testing"

func TestOceanBaseMajor(t *testing.T) {
	cases := []struct {
		version string
		want    int
	}{
		{"5.7.25-OceanBase_CE-v3.2.3", 3},
		{"5.7.25-OceanBase-v3.2.3", 3},
		{"5.7.25-OceanBase_CE-v3.2.4", 3},
		{"5.7.25-OceanBase_CE-v4.2.1", 4},
		{"5.7.25-OceanBase_CE-v4.4.2.1", 4},
		{"5.7.25-OceanBase-v4.0.0", 4},
		{"", 0},
		{"8.0.46", 0},
		{"5.7.25-OceanBase_CE", 0},
	}
	for _, tc := range cases {
		if got := OceanBaseMajor(tc.version); got != tc.want {
			t.Errorf("OceanBaseMajor(%q) = %d, want %d", tc.version, got, tc.want)
		}
	}
}
