package agent

import "testing"

func TestMaskLogLineRedactsSecrets(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		forbidden []string
		required  []string
	}{
		{
			name:      "password key value",
			input:     `2026-12-18 18:47:30 MANAGEMENT: CMD 'password secret=S3cr3tValue!'`,
			forbidden: []string{"S3cr3tValue!"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "bearer token",
			input:     `authorization: Bearer abcdefghijklmnop`,
			forbidden: []string{"abcdefghijklmnop"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "private key block",
			input:     "-----BEGIN OPENVPN PRIVATE KEY-----\nMIIBVgIBADANBgkqhki\n-----END OPENVPN PRIVATE KEY-----",
			forbidden: []string{"MIIBVgIBADANBgkqhki"},
			required:  []string{},
		},
		{
			name:      "CN and username",
			input:     `CN=td-dev-abcd1234 username=alice`,
			forbidden: []string{"td-dev-abcd1234", "alice"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "hook common_name json",
			input:     `{"event":"connected","common_name":"td-dev-zz99","remote_ip":"[REDACTED_IP]"}`,
			forbidden: []string{"td-dev-zz99"},
			required:  []string{"[REDACTED]"},
		},
		{
			name:      "ip with port",
			input:     `MANAGEMENT: Client connected from [AF_INET]192.168.0.3:44616`,
			forbidden: []string{"192.168.0.3", "44616"},
			required:  []string{"[REDACTED_ADDRESS]"},
		},
		{
			name:      "bare ipv4",
			input:     `peer 10.8.0.6 connected`,
			forbidden: []string{"10.8.0.6"},
			required:  []string{"[REDACTED_IP]"},
		},
		{
			name:      "mac address",
			input:     `client aa:bb:cc:dd:ee:ff requested`,
			forbidden: []string{"aa:bb:cc:dd:ee:ff"},
			required:  []string{"[REDACTED_MAC]"},
		},
		{
			name:      "benign line untouched",
			input:     `2026-12-18 18:47:15 us=734420 MANAGEMENT: Client disconnected`,
			forbidden: []string{"[REDACTED"},
			required:  []string{"MANAGEMENT: Client disconnected"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			masked := maskLogLine(tc.input)
			for _, bad := range tc.forbidden {
				if contains(masked, bad) {
					t.Fatalf("masked line still contains %q: %s", bad, masked)
				}
			}
			for _, want := range tc.required {
				if !contains(masked, want) {
					t.Fatalf("masked line missing %q: %s", want, masked)
				}
			}
		})
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}
