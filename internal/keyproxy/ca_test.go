package keyproxy

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLoadOrCreateAuthority(t *testing.T) {
	cases := []struct {
		name string
		// spoil changes the files between two starts, nil for none.
		spoil    func(t *testing.T, dir string)
		wantSame bool
	}{
		{name: "a second start uses the same authority, so running VMs still trust it", wantSame: true},
		{
			name: "a key that is not its certificate's is replaced, with the certificate",
			spoil: func(t *testing.T, dir string) {
				other, err := loadOrCreateAuthority(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				otherKey, err := x509.MarshalPKCS8PrivateKey(other.key)
				if err != nil {
					t.Fatal(err)
				}
				block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: otherKey})
				if err := os.WriteFile(filepath.Join(dir, "ca-key.pem"), block, 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "a missing key makes a new authority",
			spoil: func(t *testing.T, dir string) {
				if err := os.Remove(filepath.Join(dir, "ca-key.pem")); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "key-proxy")
			first, err := loadOrCreateAuthority(dir)
			if err != nil {
				t.Fatalf("first start: %v", err)
			}
			if runtime.GOOS != "windows" {
				for _, name := range []string{"ca-key.pem", "ca.pem"} {
					if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0o600 {
						t.Errorf("%s: %v, %v; want a file only its owner can read", name, info, err)
					}
				}
			}
			if tc.spoil != nil {
				tc.spoil(t, dir)
			}
			second, err := loadOrCreateAuthority(dir)
			if err != nil {
				t.Fatalf("second start: %v", err)
			}
			if same := string(first.pem) == string(second.pem); same != tc.wantSame {
				t.Errorf("the second start has the same authority: %v, want %v", same, tc.wantSame)
			}
			if !second.key.PublicKey.Equal(second.cert.PublicKey) {
				t.Errorf("the authority's key does not belong to its certificate")
			}
		})
	}
}

func TestAuthority_certificateFor(t *testing.T) {
	ca, err := loadOrCreateAuthority(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca.now = func() time.Time {
		return now
	}
	first, err := ca.certificateFor("api.anthropic.com")
	if err != nil {
		t.Fatalf("certificateFor: %v", err)
	}
	trusted := x509.NewCertPool()
	trusted.AddCert(ca.cert)
	cases := []struct {
		name    string
		host    string
		wantErr bool
	}{
		{name: "it vouches for the provider's host", host: "api.anthropic.com"},
		{name: "and for no other host", host: "api.openai.com", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := first.Leaf.Verify(x509.VerifyOptions{Roots: trusted, DNSName: tc.host, CurrentTime: now})
			if (err != nil) != tc.wantErr {
				t.Errorf("Verify for %s: %v, want an error: %v", tc.host, err, tc.wantErr)
			}
		})
	}
	if again, _ := ca.certificateFor("api.anthropic.com"); again != first {
		t.Errorf("a second ask made a new certificate, want the one already made")
	}
	now = first.Leaf.NotAfter.Add(-time.Hour)
	renewed, err := ca.certificateFor("api.anthropic.com")
	if err != nil || renewed == first || !renewed.Leaf.NotAfter.After(first.Leaf.NotAfter) {
		t.Errorf("an hour before expiry: %v, same certificate: %v; want a new, later one", err, renewed == first)
	}
}
