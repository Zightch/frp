package config

import "testing"

const testValidateKey = "00112233445566778899aabbccddeeff0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestConfigValidate(t *testing.T) {
	cfg := Config{
		Server: "127.0.0.1:7000",
		Key:    testValidateKey,
	}

	credentials, err := cfg.Validate()
	if err != nil {
		t.Fatalf("validate config: %v", err)
	}
	if credentials.ClientID == ([16]byte{}) {
		t.Fatal("expected parsed client id credentials")
	}
}

func TestConfigValidateRejectsInvalidServer(t *testing.T) {
	cases := []struct {
		name    string
		server  string
		wantErr bool
	}{
		{name: "empty host", server: ":7000", wantErr: true},
		{name: "non-numeric port", server: "127.0.0.1:abc", wantErr: true},
		{name: "port zero", server: "127.0.0.1:0", wantErr: true},
		{name: "port too large", server: "127.0.0.1:65536", wantErr: true},
		{name: "missing port", server: "127.0.0.1", wantErr: true},
		{name: "valid domain", server: "frps.example.com:7000", wantErr: false},
		{name: "valid ipv4", server: "127.0.0.1:7000", wantErr: false},
		{name: "valid ipv6", server: "[::1]:7000", wantErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Config{Server: tc.server, Key: testValidateKey}
			_, err := cfg.Validate()
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected server %q to be rejected", tc.server)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected server %q to be accepted, got %v", tc.server, err)
			}
		})
	}
}

func TestParseKeyRejectsInvalidLength(t *testing.T) {
	if _, err := ParseKey("abcd"); err == nil {
		t.Fatal("expected invalid key length error")
	}
}

func TestParseKeyRejectsUppercase(t *testing.T) {
	_, err := ParseKey("00112233445566778899aabbccddeeff0123456789abcdef0123456789abcdef0123456789abcdef0123456789ABCDEF")
	if err == nil {
		t.Fatal("expected uppercase key rejection")
	}
}
