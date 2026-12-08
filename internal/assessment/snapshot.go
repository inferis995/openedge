package assessment

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
)

// SnapshotFormat names the canonical form of a frozen assessment.
const SnapshotFormat = "openedge-assessment-v1"

// GenesisHash is the previous hash of an organization's first snapshot.
const GenesisHash = "0000000000000000000000000000000000000000000000000000000000000000"

// FrameworkRef names a catalog as the assessment used it, with the SHA-256
// of the copy it carries (questions included).
type FrameworkRef struct {
	Key     string `json:"key"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

// EvidenceRef is a file as the snapshot names it: its content is the
// SHA-256.
type EvidenceRef struct {
	ID         int64  `json:"id"`
	Framework  string `json:"framework,omitempty"`
	QuestionID string `json:"question_id,omitempty"`
	ZoneID     int64  `json:"zone_id,omitempty"`
	Filename   string `json:"filename"`
	Size       int    `json:"size"`
	SHA256     string `json:"sha256"`
	UploadedBy string `json:"uploaded_by"`
}

// Approval is how the assessment was signed off: an electronic signature
// (Compliance pack on) or a simple approval.
type Approval struct {
	Kind        string `json:"kind"` // signature | approval
	SignatureID *int64 `json:"signature_id,omitempty"`
	By          string `json:"by"`
	Name        string `json:"name"`
	Meaning     string `json:"meaning,omitempty"`
	Note        string `json:"note,omitempty"`
}

// SnapshotContent is the frozen assessment: everything its scores and its
// reports come from.
type SnapshotContent struct {
	Format       string         `json:"format"`
	OrgID        int            `json:"org_id"`
	AssessmentID int64          `json:"assessment_id"`
	Number       string         `json:"number"`
	Title        string         `json:"title"`
	Scope        Scope          `json:"scope"`
	Method       string         `json:"method"`
	Lead         string         `json:"lead"`
	Assessors    []string       `json:"assessors"`
	PreviousID   *int64         `json:"previous_id,omitempty"`
	Frameworks   []FrameworkRef `json:"frameworks"`
	Zones        []Zone         `json:"zones"`
	Answers      []Answer       `json:"answers"`
	Evidence     []EvidenceRef  `json:"evidence"`
	Result       *Result        `json:"result"`
	FrozenAt     string         `json:"frozen_at"`
	Approval     Approval       `json:"approval"`
	PrevHash     string         `json:"prev_hash"`
}

// CatalogHash is the SHA-256 of a framework copy in canonical JSON.
func CatalogHash(f *Framework) string {
	raw, _ := json.Marshal(f)
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

// Canonical is the snapshot's bytes: JSON of the struct (fields in
// declaration order, map keys sorted by encoding/json), answers and
// evidence sorted, so the same content gives the same bytes.
func (s *SnapshotContent) Canonical() ([]byte, error) {
	s.Format = SnapshotFormat
	sort.Slice(s.Answers, func(i, j int) bool { return s.Answers[i].Key() < s.Answers[j].Key() })
	sort.Slice(s.Evidence, func(i, j int) bool { return s.Evidence[i].ID < s.Evidence[j].ID })
	if s.Assessors == nil {
		s.Assessors = []string{}
	}
	return json.Marshal(s)
}

// HashOf is the snapshot's hash: SHA-256 over the format line, the
// previous snapshot's hash and the canonical bytes. The previous hash is in
// the bytes as well; it is repeated in front so that a reader can check the
// link without parsing the JSON.
func HashOf(prevHash string, canonical []byte) string {
	h := sha256.New()
	h.Write([]byte(SnapshotFormat + "\n" + prevHash + "\n"))
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

// StoredSnapshot is a snapshot as kept: its bytes and hashes.
type StoredSnapshot struct {
	ID           int64  `json:"id"`
	AssessmentID int64  `json:"assessment_id"`
	Content      []byte `json:"-"`
	Hash         string `json:"hash"`
	PrevHash     string `json:"prev_hash"`
}

// Break is the first snapshot of a chain that does not verify.
type Break struct {
	SnapshotID   int64  `json:"snapshot_id"`
	AssessmentID int64  `json:"assessment_id"`
	Kind         string `json:"kind"` // hash_mismatch | link_mismatch | content_mismatch
	Detail       string `json:"detail"`
}

// VerifyChain checks an organization's snapshots in order: each one's bytes
// give its hash, its previous hash is the hash of the one before (the
// genesis hash for the first), and the previous hash written inside the
// bytes is the same.
func VerifyChain(snaps []StoredSnapshot) *Break {
	prev := GenesisHash
	for _, s := range snaps {
		if s.PrevHash != prev {
			return &Break{SnapshotID: s.ID, AssessmentID: s.AssessmentID, Kind: "link_mismatch",
				Detail: fmt.Sprintf("previous hash %s…, the chain has %s…", short(s.PrevHash), short(prev))}
		}
		var c struct {
			PrevHash string `json:"prev_hash"`
		}
		if err := json.Unmarshal(s.Content, &c); err != nil || c.PrevHash != s.PrevHash {
			return &Break{SnapshotID: s.ID, AssessmentID: s.AssessmentID, Kind: "content_mismatch", Detail: "the content names another previous hash"}
		}
		if got := HashOf(s.PrevHash, s.Content); got != s.Hash {
			return &Break{SnapshotID: s.ID, AssessmentID: s.AssessmentID, Kind: "hash_mismatch",
				Detail: fmt.Sprintf("content gives %s…, recorded %s…", short(got), short(s.Hash))}
		}
		prev = s.Hash
	}
	return nil
}

func short(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
