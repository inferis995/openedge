package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/version"
)

// Image signature verification (docs/development/RELEASES.md, "Verifying images").
//
// The release workflow signs every image it publishes with cosign, keyless:
// the certificate says which workflow, in which repository, at which tag,
// produced it. With OPENEDGE_VERIFY_SIGNATURES=true driver-manager refuses to
// start a driver, or apply an OTA image, whose signature does not verify
// against that identity.
//
// Off by default, and it has to be: a server built with `make start` runs
// images it compiled itself (industrial-driver-*:latest), which nobody
// signed, and verification needs the public Sigstore services (Fulcio's root
// and the Rekor transparency log), which an air-gapped plant cannot reach.
// It is meant for edge boxes that pull from the registry.
//
// Verification runs the cosign binary (shipped in the driver-manager image)
// against the image's registry DIGEST, never its tag, so what was verified is
// the content that runs. A verified digest is remembered, so a driver that
// restarts does not go back to the network.

const (
	defaultSignatureIssuer = "https://token.actions.githubusercontent.com"
	// The release workflow of this repository, at a vX.Y.Z tag. A fork that
	// publishes its own images sets OPENEDGE_SIGNATURE_IDENTITY_REGEXP.
	defaultSignatureIdentity = `^https://github\.com/inferis995/openedge/\.github/workflows/build\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+.*$`
	cosignTimeout            = 2 * time.Minute

	// ErrCodeImageSignature: the image is unsigned, or not signed by the
	// expected release workflow.
	ErrCodeImageSignature = "ERR_DRIVER_IMAGE_SIGNATURE"
)

type signatureVerifier struct {
	enabled  bool
	cosign   string
	identity string
	issuer   string

	mu       sync.Mutex
	verified map[string]bool // digest refs that verified

	// run executes cosign; replaced in tests.
	run func(ctx context.Context, name string, args ...string) ([]byte, error)
}

func signatureVerifierFromEnv() *signatureVerifier {
	return &signatureVerifier{
		enabled:  strings.EqualFold(strings.TrimSpace(os.Getenv("OPENEDGE_VERIFY_SIGNATURES")), "true"),
		cosign:   getEnv("OPENEDGE_COSIGN_BIN", "cosign"),
		identity: getEnv("OPENEDGE_SIGNATURE_IDENTITY_REGEXP", defaultSignatureIdentity),
		issuer:   getEnv("OPENEDGE_SIGNATURE_OIDC_ISSUER", defaultSignatureIssuer),
		verified: map[string]bool{},
		run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).CombinedOutput()
		},
	}
}

// imageVerifier is consulted before any image is run. Package-level, like
// the rest of driver-manager's environment-derived configuration.
var imageVerifier = signatureVerifierFromEnv()

// digestRef picks the registry digest of an image ("repo@sha256:...") from
// what `docker image inspect` reports, preferring the repository the image
// was asked for. An image built locally has none.
func digestRef(image string, repoDigests []string) (string, error) {
	repo := image
	if i := strings.Index(repo, "@"); i >= 0 {
		repo = repo[:i]
	} else if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	for _, d := range repoDigests {
		if strings.HasPrefix(d, repo+"@") {
			return d, nil
		}
	}
	if len(repoDigests) > 0 {
		return repoDigests[0], nil
	}
	return "", fmt.Errorf("image %s has no registry digest (built locally?): it cannot carry a signature", image)
}

// Verify checks the signature of image, whose registry digests are
// repoDigests. It returns nil when verification is disabled.
func (v *signatureVerifier) Verify(ctx context.Context, image string, repoDigests []string) error {
	if v == nil || !v.enabled {
		return nil
	}
	ref, err := digestRef(image, repoDigests)
	if err != nil {
		return fmt.Errorf("%s: signature verification: %w", ErrCodeImageSignature, err)
	}
	v.mu.Lock()
	done := v.verified[ref]
	v.mu.Unlock()
	if done {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, cosignTimeout)
	defer cancel()
	out, err := v.run(ctx, v.cosign, "verify",
		"--certificate-identity-regexp", v.identity,
		"--certificate-oidc-issuer", v.issuer,
		"--output", "text",
		ref)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("%s: %s did not verify: %v: %s", ErrCodeImageSignature, ref, err, msg)
	}
	v.mu.Lock()
	v.verified[ref] = true
	v.mu.Unlock()
	log.Printf("[DRIVER-MANAGER] Signature verified for %s", ref)
	return nil
}

// verifyLocalImage inspects an image already in the local store and verifies
// its signature.
func (m *Manager) verifyLocalImage(ctx context.Context, imageName string) error {
	if !imageVerifier.enabled {
		return nil
	}
	inspect, err := m.dockerClient.ImageInspect(ctx, imageName)
	if err != nil {
		return fmt.Errorf("%s: inspecting %s: %w", ErrCodeImageSignature, imageName, err)
	}
	return imageVerifier.Verify(ctx, imageName, inspect.RepoDigests)
}

// agentVersion is the version this box reports in its heartbeat and its
// update checks: AGENT_VERSION when the installer set a real one, otherwise
// the release this binary was built from.
func agentVersion() string {
	v := strings.TrimSpace(os.Getenv("AGENT_VERSION"))
	switch v {
	case "", "edge", "unknown", "latest":
		return version.Get().Version
	}
	return v
}
