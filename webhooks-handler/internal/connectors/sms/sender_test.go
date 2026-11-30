package sms

import "testing"

func TestParsePhone(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    int64
		wantErr bool
	}{
		{"BG with leading trunk zero", "+359 0888 123 456", 359888123456, false},
		{"BG without trunk zero", "+359 888 123 456", 359888123456, false},
		{"BG with 00 international prefix and trunk zero", "00359 0888 123 456", 359888123456, false},
		{"BG with 00 international prefix no trunk zero", "00359 888 123 456", 359888123456, false},
		{"raw digits with trunk zero", "3590888123456", 359888123456, false},
		{"raw digits no trunk zero", "359888123456", 359888123456, false},
		{"non-BG number rejected", "+44 7700 900123", 0, true},
		{"another non-BG rejected", "491701234567", 0, true},
		{"empty", "", 0, true},
		{"BG too short", "+359 888 123", 0, true},
		{"BG too long", "+359 888 123 4567", 0, true},
		{"BG landline rejected", "+359 2 123 4567", 0, true},
		{"BG 098 rejected", "+359 98 123 4567", 0, true},
		{"BG 087 accepted", "+359 87 123 4567", 359871234567, false},
		{"BG 089 with trunk zero accepted", "+359 089 123 4567", 359891234567, false},
		{"BG with trunk zero, too short", "+359 0888 123", 0, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParsePhone(c.input)
			if c.wantErr {
				if err == nil {
					t.Errorf("ParsePhone(%q) expected error, got %d", c.input, got)
				}
				return
			}
			if err != nil {
				t.Errorf("ParsePhone(%q) unexpected error: %v", c.input, err)
			}
			if got != c.want {
				t.Errorf("ParsePhone(%q) = %d, want %d", c.input, got, c.want)
			}
		})
	}
}
