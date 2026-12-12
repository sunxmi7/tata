package tata

import "testing"

func TestAppleStoreHosts(t *testing.T) {
	prodOnly := []string{appleStoreProdBase}
	sandboxFirst := []string{appleStoreSandboxBase, appleStoreProdBase}
	prodFirst := []string{appleStoreProdBase, appleStoreSandboxBase}

	cases := []struct {
		hint   string
		prefer bool
		want   []string
	}{
		{hint: "", prefer: false, want: prodOnly},
		{hint: "Sandbox", prefer: false, want: prodOnly},
		{hint: "Production", prefer: false, want: prodOnly},
		{hint: "", prefer: true, want: sandboxFirst},
		{hint: "Sandbox", prefer: true, want: sandboxFirst},
		{hint: "Production", prefer: true, want: prodFirst},
	}
	for _, tc := range cases {
		got := appleStoreHosts(tc.hint, tc.prefer)
		if len(got) != len(tc.want) {
			t.Fatalf("hint %q prefer %v: %#v", tc.hint, tc.prefer, got)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("hint %q prefer %v: %#v", tc.hint, tc.prefer, got)
			}
		}
	}
}
