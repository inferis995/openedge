package signer

import (
	"os"
	"testing"
)

func TestSignVerify(t *testing.T) {
	if os.Getenv("JWT_SECRET") == "" && os.Getenv("OPENEDGE_COMPLIANCE_SIGNING_KEY_FILE") == "" {
		t.Setenv("JWT_SECRET", "test-secret-key-minimum-32-characters-long")
	}
	sig, err := Sign([]byte("digest"))
	if err != nil {
		t.Fatal(err)
	}
	pub := PublicKey()
	if !Verify(pub, []byte("digest"), sig) {
		t.Fatal("own signature")
	}
	if Verify(pub, []byte("digest!"), sig) || Verify(pub, []byte("digest"), sig[:10]) || Verify("garbage", []byte("digest"), sig) {
		t.Fatal("a wrong signature verified")
	}
	if len(Fingerprint()) != 32 || FingerprintOf(pub) != Fingerprint() || Source() == "" {
		t.Fatalf("fingerprint %q source %q", Fingerprint(), Source())
	}
}
