package crypto

import (
	"errors"
	"testing"
)

func TestSealAndOpen(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	sealed, err := Seal("segreto")
	if err != nil || !Sealed(sealed) || sealed == "segreto" {
		t.Fatalf("Seal: %q, %v", sealed, err)
	}
	for stored, want := range map[string]string{sealed: "segreto", "stored-before": "stored-before", "": ""} {
		if got, oerr := Open(stored); oerr != nil || got != want {
			t.Errorf("Open(%q) = %q, %v; want %q", stored, got, oerr, want)
		}
	}

	// Another key, or none: an error, never the encrypted text as if it were
	// the password.
	t.Setenv("ENCRYPTION_KEY", "fedcba9876543210fedcba9876543210")
	if got, oerr := Open(sealed); !errors.Is(oerr, ErrWrongKey) || got != "" {
		t.Errorf("with another key: %q, %v", got, oerr)
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if got, oerr := Open(sealed); !errors.Is(oerr, ErrNoEncryptionKey) || got != "" {
		t.Errorf("without a key: %q, %v", got, oerr)
	}
	if got, serr := Seal("segreto"); serr != nil || got != "segreto" {
		t.Errorf("an installation without a key keeps working: %q, %v", got, serr)
	}
}

// A driver reads its own device's password, and nobody else's.
func TestOneKeyPerGateway(t *testing.T) {
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef")
	seven, eight := GatewayKey(7), GatewayKey(8)
	if seven == eight || seven != GatewayKey(7) {
		t.Fatalf("keys %q and %q", seven, eight)
	}
	sealed, err := SealWith(seven, "plc")
	if err != nil || !Sealed(sealed) {
		t.Fatalf("SealWith: %q, %v", sealed, err)
	}
	if got, oerr := OpenWith(seven, sealed); oerr != nil || got != "plc" {
		t.Errorf("its own: %q, %v", got, oerr)
	}
	if got, oerr := OpenWith(eight, sealed); !errors.Is(oerr, ErrWrongKey) || got != "" {
		t.Errorf("another gateway's: %q, %v", got, oerr)
	}
	if got, oerr := Open(sealed); !errors.Is(oerr, ErrWrongKey) || got != "" {
		t.Errorf("with ENCRYPTION_KEY itself: %q, %v", got, oerr)
	}
	if _, serr := SealWith("not a key", "plc"); serr == nil {
		t.Error("a key that is not one was taken")
	}
	t.Setenv("ENCRYPTION_KEY", "")
	if k := GatewayKey(7); k != "" {
		t.Errorf("a key from nothing: %q", k)
	}
	if got, serr := SealWith("", "plc"); serr != nil || got != "plc" {
		t.Errorf("without a key it stays as it is: %q, %v", got, serr)
	}
}
