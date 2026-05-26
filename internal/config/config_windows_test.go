package config

import (
	"bytes"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Tests target a separate HKCU\Software\login2ntfy_test key so they don't
// trample an installed copy of the app's settings.
const testRegPath = `Software\login2ntfy_test`

func TestDPAPIRoundTrip(t *testing.T) {
	plaintext := []byte("hunter2-and-a-bit-of-pepper")
	enc, err := Protect(plaintext)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	if bytes.Equal(enc, plaintext) {
		t.Fatalf("ciphertext equals plaintext")
	}
	dec, err := Unprotect(enc)
	if err != nil {
		t.Fatalf("Unprotect: %v", err)
	}
	if !bytes.Equal(dec, plaintext) {
		t.Fatalf("round-trip mismatch: got %q want %q", dec, plaintext)
	}
}

func TestProtectEmpty(t *testing.T) {
	enc, err := Protect(nil)
	if err != nil {
		t.Fatalf("Protect(nil): %v", err)
	}
	if enc != nil {
		t.Fatalf("Protect(nil) returned non-nil bytes")
	}
}

func TestDefaultsWhenKeyMissing(t *testing.T) {
	// Make sure the test key doesn't exist.
	registry.DeleteKey(registry.CURRENT_USER, testRegPath)
	s, err := loadFrom(testRegPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	def := Defaults()
	if s != def {
		t.Fatalf("missing key should yield defaults\n got=%+v\nwant=%+v", s, def)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	defer registry.DeleteKey(registry.CURRENT_USER, testRegPath)

	want := Settings{
		Server:          "https://ntfy.example.com",
		Topic:           "my-topic",
		AuthMode:        AuthBasic,
		Username:        "alice",
		Password:        "p@ssword!",
		Token:           "tok_abc",
		NotifyLogon:     true,
		NotifyUnlock:    false,
		NotifyRDP:       true,
		Autostart:       true,
		Priority:        4,
		CooldownMinutes: 7,
		LogonText:       "Hello from Logon!",
		UnlockText:      "",
		RDPText:         "RDP in!",
		IncludeEvent:    true,
		IncludeUser:     false,
		IncludeHost:     true,
		IncludeTime:     false,
		IncludeRemote:   true,
	}
	if err := saveTo(testRegPath, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := loadFrom(testRegPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Fatalf("round-trip mismatch:\n got=%+v\nwant=%+v", got, want)
	}
}

func TestEmptyCredentialsAreNotPersisted(t *testing.T) {
	defer registry.DeleteKey(registry.CURRENT_USER, testRegPath)

	s := Defaults()
	s.Server = "https://example.com"
	s.Topic = "t"
	// Password and Token left empty.
	if err := saveTo(testRegPath, s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, testRegPath, registry.QUERY_VALUE)
	if err != nil {
		t.Fatalf("OpenKey: %v", err)
	}
	defer k.Close()
	if _, _, err := k.GetBinaryValue("PasswordEnc"); err == nil {
		t.Fatalf("PasswordEnc should not exist when password is empty")
	}
	if _, _, err := k.GetBinaryValue("TokenEnc"); err == nil {
		t.Fatalf("TokenEnc should not exist when token is empty")
	}
}

func TestCooldownDefaultIs5(t *testing.T) {
	d := Defaults()
	if d.CooldownMinutes != 5 {
		t.Fatalf("default CooldownMinutes = %d, want 5", d.CooldownMinutes)
	}
}
