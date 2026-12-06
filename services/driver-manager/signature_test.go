package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestDigestRefPrefersTheRequestedRepository(t *testing.T) {
	digests := []string{
		"mirror.local/openedge-driver-s7@sha256:aaa",
		"ghcr.io/inferis995/openedge-driver-s7@sha256:bbb",
	}
	got, err := digestRef("ghcr.io/inferis995/openedge-driver-s7:3.21.0", digests)
	if err != nil || got != "ghcr.io/inferis995/openedge-driver-s7@sha256:bbb" {
		t.Fatalf("digestRef = %q, %v", got, err)
	}
	// A registry with a port: the colon of the port is not a tag.
	got, err = digestRef("registry:5000/openedge-driver-s7", []string{"registry:5000/openedge-driver-s7@sha256:ccc"})
	if err != nil || got != "registry:5000/openedge-driver-s7@sha256:ccc" {
		t.Fatalf("digestRef with a port = %q, %v", got, err)
	}
	if _, err := digestRef("industrial-driver-s7:latest", nil); err == nil {
		t.Fatal("a locally built image has no digest and must not verify")
	}
}

func TestVerifierIsOffByDefault(t *testing.T) {
	t.Setenv("OPENEDGE_VERIFY_SIGNATURES", "")
	v := signatureVerifierFromEnv()
	v.run = func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("cosign must not run when verification is off")
		return nil, nil
	}
	if err := v.Verify(context.Background(), "industrial-driver-s7:latest", nil); err != nil {
		t.Fatalf("verification off must accept a local image: %v", err)
	}
}

func TestVerifierRunsCosignOnTheDigestAndRemembersIt(t *testing.T) {
	t.Setenv("OPENEDGE_VERIFY_SIGNATURES", "true")
	v := signatureVerifierFromEnv()
	calls := 0
	var args []string
	v.run = func(_ context.Context, name string, a ...string) ([]byte, error) {
		calls++
		args = append([]string{name}, a...)
		return nil, nil
	}
	ref := "ghcr.io/inferis995/openedge-driver-s7@sha256:bbb"
	for i := 0; i < 2; i++ {
		if err := v.Verify(context.Background(), "ghcr.io/inferis995/openedge-driver-s7:3.21.0", []string{ref}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("cosign ran %d times; a verified digest must be remembered", calls)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"cosign verify", "--certificate-oidc-issuer " + defaultSignatureIssuer, ref} {
		if !strings.Contains(joined, want) {
			t.Errorf("cosign arguments %q do not contain %q", joined, want)
		}
	}
	if args[len(args)-1] != ref {
		t.Errorf("cosign must verify the digest, not the tag: %v", args)
	}
}

func TestVerifierRefusesWhatDoesNotVerify(t *testing.T) {
	t.Setenv("OPENEDGE_VERIFY_SIGNATURES", "true")
	v := signatureVerifierFromEnv()
	v.run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("Error: no matching signatures"), errors.New("exit status 1")
	}
	err := v.Verify(context.Background(), "ghcr.io/x/openedge-driver-s7:1.0.0", []string{"ghcr.io/x/openedge-driver-s7@sha256:ddd"})
	if err == nil || !strings.Contains(err.Error(), ErrCodeImageSignature) {
		t.Fatalf("an unsigned image must be refused with %s, got %v", ErrCodeImageSignature, err)
	}
	// And a local image, with verification on, is refused too.
	if err := v.Verify(context.Background(), "industrial-driver-s7:latest", nil); err == nil {
		t.Fatal("verification on must refuse an image with no registry digest")
	}
}

func TestDefaultIdentityIsThisRepositorysReleaseWorkflow(t *testing.T) {
	// The workflow that signs is build.yml, at a tag; edge_images_test.go
	// already ties build.yml to the image names.
	if !strings.Contains(defaultSignatureIdentity, `\.github/workflows/build\.yml@refs/tags/v`) {
		t.Fatalf("default identity %q no longer names the release workflow", defaultSignatureIdentity)
	}
}

func TestAgentVersionFallsBackToTheBinary(t *testing.T) {
	t.Setenv("AGENT_VERSION", "edge")
	if got := agentVersion(); got == "edge" || got == "" {
		t.Fatalf("placeholder AGENT_VERSION must give way to the binary's version, got %q", got)
	}
	t.Setenv("AGENT_VERSION", "3.21.0")
	if got := agentVersion(); got != "3.21.0" {
		t.Fatalf("a real AGENT_VERSION wins, got %q", got)
	}
}
