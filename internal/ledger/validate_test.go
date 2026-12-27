package ledger

import "testing"

func TestValidate(t *testing.T) {
	good := []Entry{{1, -500}, {2, 500}}
	tests := []struct {
		name    string
		key     string
		entries []Entry
		wantErr bool
	}{
		{"valid", "k1", good, false},
		{"no key", "", good, true},
		{"one entry", "k1", good[:1], true},
		{"zero amount", "k1", []Entry{{1, 0}, {2, 0}}, true},
		{"too large", "k1", []Entry{{1, -maxAmount - 1}, {2, maxAmount + 1}}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validate("transfer", tc.key, tc.entries)
			if (err != nil) != tc.wantErr {
				t.Errorf("got %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
