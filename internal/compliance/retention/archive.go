package retention

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/compliance/signer"
)

// ArchiveFormat names an archive's manifest.
const ArchiveFormat = "openedge-archive-v1"

// ManifestFile is one data file of an archive.
type ManifestFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Rows   int64  `json:"rows"`
	Bytes  int64  `json:"bytes"`
}

// Manifest says what an archive holds. It is signed (manifest.sig): the
// checksums prove the files, the signature proves the manifest.
type Manifest struct {
	Format         string         `json:"format"`
	OrgID          int            `json:"org_id"`
	DataClass      string         `json:"data_class"`
	PolicyID       int            `json:"policy_id,omitempty"`
	PolicyName     string         `json:"policy_name,omitempty"`
	RetainDays     int            `json:"retain_days,omitempty"`
	Cutoff         string         `json:"cutoff"`
	HoldsRespected []int          `json:"holds_respected"`
	CreatedAt      string         `json:"created_at"`
	Files          []ManifestFile `json:"files"`
	Rows           int64          `json:"rows"`
	// Extra: for an audit archive the chain's purged range, so the chain
	// left in the database can be joined to the archive.
	Extra          map[string]interface{} `json:"extra,omitempty"`
	PublicKey      string                 `json:"public_key"`
	KeyFingerprint string                 `json:"key_fingerprint"`
}

// archiveFile is a file to put in an archive.
type archiveFile struct {
	name string
	data []byte
	rows int64
}

// BuildArchive writes the files and a signed manifest into a zip: the
// archive, its SHA-256, the manifest and its signature.
func BuildArchive(m *Manifest, files []archiveFile) ([]byte, string, string, error) {
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	m.Format = ArchiveFormat
	m.PublicKey, m.KeyFingerprint = signer.PublicKey(), signer.Fingerprint()
	m.Files = nil
	m.Rows = 0
	for _, f := range files {
		sum := sha256.Sum256(f.data)
		m.Files = append(m.Files, ManifestFile{Name: f.name, SHA256: hex.EncodeToString(sum[:]), Rows: f.rows, Bytes: int64(len(f.data))})
		m.Rows += f.rows
	}
	if m.Files == nil {
		m.Files = []ManifestFile{}
	}
	if m.HoldsRespected == nil {
		m.HoldsRespected = []int{}
	}
	manifest, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, "", "", err
	}
	sig, err := signer.Sign(manifest)
	if err != nil {
		return nil, "", "", err
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	put := func(name string, data []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Unix(0, 0).UTC()})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	}
	for _, f := range files {
		if err := put("records/"+f.name, f.data); err != nil {
			return nil, "", "", err
		}
	}
	if err := put("manifest.json", manifest); err != nil {
		return nil, "", "", err
	}
	if err := put("manifest.sig", []byte(sig+"\n")); err != nil {
		return nil, "", "", err
	}
	if err := zw.Close(); err != nil {
		return nil, "", "", err
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]), sig, nil
}

// ArchiveCheck is the verification of an archive.
type ArchiveCheck struct {
	OK             bool     `json:"ok"`
	SignatureValid bool     `json:"signature_valid"`
	CurrentKey     bool     `json:"current_key"`
	Files          int      `json:"files"`
	Rows           int64    `json:"rows"`
	Problems       []string `json:"problems,omitempty"`
	Manifest       Manifest `json:"manifest"`
}

// VerifyArchive checks an archive on its own: the manifest's signature
// under the key it names, and every file against its checksum.
func VerifyArchive(data []byte) (*ArchiveCheck, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a zip archive: %w", err)
	}
	read := map[string][]byte{}
	for _, f := range zr.File {
		if f.UncompressedSize64 > 1<<32 {
			return nil, errors.New("archive entry too large")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, 1<<32))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		read[f.Name] = b
	}
	manifest, ok := read["manifest.json"]
	if !ok {
		return nil, errors.New("the archive has no manifest.json")
	}
	c := &ArchiveCheck{}
	if err := json.Unmarshal(manifest, &c.Manifest); err != nil {
		return nil, fmt.Errorf("manifest: %w", err)
	}
	c.SignatureValid = signer.Verify(c.Manifest.PublicKey, manifest, string(bytes.TrimSpace(read["manifest.sig"])))
	c.CurrentKey = c.Manifest.PublicKey == signer.PublicKey()
	if !c.SignatureValid {
		c.Problems = append(c.Problems, "the manifest's signature does not verify")
	}
	for _, f := range c.Manifest.Files {
		b, ok := read["records/"+f.Name]
		if !ok {
			c.Problems = append(c.Problems, "missing file "+f.Name)
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != f.SHA256 {
			c.Problems = append(c.Problems, "checksum mismatch: "+f.Name)
		}
		c.Files++
		c.Rows += f.Rows
	}
	c.OK = len(c.Problems) == 0
	return c, nil
}
