package otassets

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// CSAF 2.0 (OASIS Common Security Advisory Framework): the format Siemens
// ProductCERT, Schneider Electric, Rockwell Automation, CISA's ICS
// advisories and others publish their advisories in. ParseCSAF reads the
// part the inventory needs: the document's identity, the product tree
// flattened to one Product per leaf (vendor, family, name, an exact version
// or a version range, the identification helpers), and each vulnerability
// with its CVE, CVSS v3/v4 scores, the products it affects and those where
// it is fixed, and the remediations.

// Product is a leaf of an advisory's product tree.
type Product struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Vendor   string   `json:"vendor,omitempty"`
	Family   string   `json:"family,omitempty"`
	Product  string   `json:"product,omitempty"`
	Version  string   `json:"version,omitempty"`
	Range    *Range   `json:"range,omitempty"`
	CPE      string   `json:"cpe,omitempty"`
	PURL     string   `json:"purl,omitempty"`
	Models   []string `json:"models,omitempty"`
	SKUs     []string `json:"skus,omitempty"`
	Platform string   `json:"platform,omitempty"`
}

// Remediation is what an advisory says to do.
type Remediation struct {
	Category string   `json:"category"`
	Details  string   `json:"details"`
	URL      string   `json:"url,omitempty"`
	Products []string `json:"products,omitempty"`
}

// Vulnerability is one vulnerability of an advisory.
type Vulnerability struct {
	ID           int64         `json:"id,omitempty"`
	CVE          string        `json:"cve"`
	Title        string        `json:"title"`
	CWE          string        `json:"cwe,omitempty"`
	CVSS3        *float64      `json:"cvss3,omitempty"`
	CVSS3Vector  string        `json:"cvss3_vector,omitempty"`
	CVSS4        *float64      `json:"cvss4,omitempty"`
	CVSS4Vector  string        `json:"cvss4_vector,omitempty"`
	KEV          bool          `json:"kev"`
	Affected     []string      `json:"affected"`
	Fixed        []string      `json:"fixed"`
	Remediations []Remediation `json:"remediations"`
}

// Score is the CVSS a vulnerability is ranked by: v4 when given, else v3.
func (v *Vulnerability) Score() *float64 {
	if v.CVSS4 != nil {
		return v.CVSS4
	}
	return v.CVSS3
}

// Advisory is a CSAF document as the inventory keeps it.
type Advisory struct {
	ID             int64           `json:"id,omitempty"`
	TrackingID     string          `json:"tracking_id"`
	Title          string          `json:"title"`
	Publisher      string          `json:"publisher"`
	Version        string          `json:"version"`
	ReleaseDate    *time.Time      `json:"release_date,omitempty"`
	CurrentRelease *time.Time      `json:"current_release,omitempty"`
	Products       []Product       `json:"products"`
	Vulns          []Vulnerability `json:"vulnerabilities"`
	Notes          string          `json:"notes,omitempty"`
	Source         string          `json:"source,omitempty"`
	URL            string          `json:"url,omitempty"`
	SHA256         string          `json:"sha256,omitempty"`
	ImportedBy     string          `json:"imported_by,omitempty"`
	ImportedAt     *time.Time      `json:"imported_at,omitempty"`
	// Figures of the list.
	VulnCount int      `json:"vulnerability_count"`
	MaxScore  *float64 `json:"max_score,omitempty"`
	Matches   int      `json:"matches"`
	Confirmed int      `json:"confirmed"`
}

// Product finds a product by id.
func (a *Advisory) Product(id string) *Product {
	for i := range a.Products {
		if a.Products[i].ID == id {
			return &a.Products[i]
		}
	}
	return nil
}

type csafDoc struct {
	Document struct {
		Category    string `json:"category"`
		CSAFVersion string `json:"csaf_version"`
		Title       string `json:"title"`
		Publisher   struct {
			Name string `json:"name"`
		} `json:"publisher"`
		Tracking struct {
			ID                 string `json:"id"`
			Version            string `json:"version"`
			InitialReleaseDate string `json:"initial_release_date"`
			CurrentReleaseDate string `json:"current_release_date"`
		} `json:"tracking"`
		Notes []csafNote `json:"notes"`
	} `json:"document"`
	ProductTree struct {
		Branches         []csafBranch      `json:"branches"`
		FullProductNames []csafFullProduct `json:"full_product_names"`
		Relationships    []struct {
			Category            string          `json:"category"`
			FullProductName     csafFullProduct `json:"full_product_name"`
			ProductReference    string          `json:"product_reference"`
			RelatesToProductRef string          `json:"relates_to_product_reference"`
		} `json:"relationships"`
	} `json:"product_tree"`
	Vulnerabilities []struct {
		CVE   string `json:"cve"`
		Title string `json:"title"`
		CWE   *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"cwe"`
		Notes         []csafNote `json:"notes"`
		ProductStatus struct {
			KnownAffected []string `json:"known_affected"`
			FirstAffected []string `json:"first_affected"`
			LastAffected  []string `json:"last_affected"`
			Fixed         []string `json:"fixed"`
			FirstFixed    []string `json:"first_fixed"`
		} `json:"product_status"`
		Scores []struct {
			Products []string `json:"products"`
			CVSSv3   *struct {
				BaseScore    float64 `json:"baseScore"`
				VectorString string  `json:"vectorString"`
			} `json:"cvss_v3"`
			CVSSv4 *struct {
				BaseScore    float64 `json:"baseScore"`
				VectorString string  `json:"vectorString"`
			} `json:"cvss_v4"`
		} `json:"scores"`
		Remediations []struct {
			Category   string   `json:"category"`
			Details    string   `json:"details"`
			URL        string   `json:"url"`
			ProductIDs []string `json:"product_ids"`
		} `json:"remediations"`
		Threats []struct {
			Category string `json:"category"`
			Details  string `json:"details"`
		} `json:"threats"`
		References []struct {
			URL     string `json:"url"`
			Summary string `json:"summary"`
		} `json:"references"`
		Flags []struct {
			Label string `json:"label"`
		} `json:"flags"`
	} `json:"vulnerabilities"`
}

type csafNote struct {
	Category string `json:"category"`
	Title    string `json:"title"`
	Text     string `json:"text"`
}

type csafHelper struct {
	CPE          string   `json:"cpe"`
	PURL         string   `json:"purl"`
	ModelNumbers []string `json:"model_numbers"`
	SKUs         []string `json:"skus"`
}

type csafFullProduct struct {
	Name      string      `json:"name"`
	ProductID string      `json:"product_id"`
	Helper    *csafHelper `json:"product_identification_helper"`
}

type csafBranch struct {
	Category string           `json:"category"`
	Name     string           `json:"name"`
	Branches []csafBranch     `json:"branches"`
	Product  *csafFullProduct `json:"product"`
}

// MaxCSAFBytes bounds a CSAF document.
const MaxCSAFBytes = 32 << 20

// IsCSAF reports whether a JSON document looks like a CSAF advisory.
func IsCSAF(raw []byte) bool {
	var probe struct {
		Document *struct {
			CSAFVersion string `json:"csaf_version"`
		} `json:"document"`
	}
	return json.Unmarshal(raw, &probe) == nil && probe.Document != nil && probe.Document.CSAFVersion != ""
}

// ParseCSAF reads a CSAF 2.0 advisory.
//
//nolint:gocyclo // one block per part of the document
func ParseCSAF(raw []byte) (*Advisory, error) {
	var d csafDoc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, invalid("not a CSAF JSON document: %v", err)
	}
	if !strings.HasPrefix(d.Document.CSAFVersion, "2.") {
		return nil, invalid("not a CSAF 2.x document (csaf_version %q)", d.Document.CSAFVersion)
	}
	if strings.TrimSpace(d.Document.Tracking.ID) == "" {
		return nil, invalid("the advisory has no tracking id")
	}
	a := &Advisory{TrackingID: strings.TrimSpace(d.Document.Tracking.ID), Title: strings.TrimSpace(d.Document.Title),
		Publisher: d.Document.Publisher.Name, Version: d.Document.Tracking.Version}
	if t, err := time.Parse(time.RFC3339, d.Document.Tracking.InitialReleaseDate); err == nil {
		a.ReleaseDate = &t
	}
	if t, err := time.Parse(time.RFC3339, d.Document.Tracking.CurrentReleaseDate); err == nil {
		a.CurrentRelease = &t
	}
	for _, n := range d.Document.Notes {
		if n.Category == "summary" || n.Category == "general" && a.Notes == "" {
			a.Notes = strings.TrimSpace(n.Text)
		}
	}
	seen := map[string]bool{}
	var walk func(b csafBranch, p Product)
	walk = func(b csafBranch, p Product) {
		switch b.Category {
		case "vendor":
			p.Vendor = b.Name
		case "product_family":
			if p.Family == "" {
				p.Family = b.Name
			} else {
				p.Family += " " + b.Name
			}
		case "product_name":
			p.Product = b.Name
		case "product_version":
			p.Version = b.Name
		case "product_version_range":
			if r, ok := ParseRange(b.Name); ok {
				p.Range = &r
			} else {
				p.Version = b.Name
			}
		case "service_pack", "patch_level":
			if p.Version != "" {
				p.Version += " " + b.Name
			}
		}
		if b.Product != nil {
			leaf := p
			leaf.ID, leaf.Name = b.Product.ProductID, b.Product.Name
			applyHelper(&leaf, b.Product.Helper)
			if leaf.Product == "" {
				leaf.Product = leaf.Name
			}
			if leaf.ID != "" && !seen[leaf.ID] {
				seen[leaf.ID] = true
				a.Products = append(a.Products, leaf)
			}
		}
		for _, c := range b.Branches {
			walk(c, p)
		}
	}
	for _, b := range d.ProductTree.Branches {
		walk(b, Product{})
	}
	for _, fp := range d.ProductTree.FullProductNames {
		if fp.ProductID == "" || seen[fp.ProductID] {
			continue
		}
		p := Product{ID: fp.ProductID, Name: fp.Name, Product: fp.Name}
		applyHelper(&p, fp.Helper)
		// A full product name may carry its version range in the name:
		// "SIMATIC S7-1500 CPU family < V2.9.2".
		splitNameRange(&p)
		seen[p.ID] = true
		a.Products = append(a.Products, p)
	}
	for _, r := range d.ProductTree.Relationships {
		id := r.FullProductName.ProductID
		if id == "" || seen[id] {
			continue
		}
		// "firmware X installed on device Y": matched as the component, on
		// the platform it relates to.
		comp := a.Product(r.ProductReference)
		plat := a.Product(r.RelatesToProductRef)
		p := Product{ID: id, Name: r.FullProductName.Name}
		if comp != nil {
			p = *comp
			p.ID, p.Name = id, r.FullProductName.Name
		}
		if plat != nil {
			p.Platform = strings.TrimSpace(plat.Product + " " + plat.Version)
			if p.Vendor == "" {
				p.Vendor = plat.Vendor
			}
		}
		seen[id] = true
		a.Products = append(a.Products, p)
	}
	for iV := range d.Vulnerabilities {
		v := &d.Vulnerabilities[iV]
		x := Vulnerability{CVE: strings.TrimSpace(v.CVE), Title: strings.TrimSpace(v.Title), Affected: []string{}, Fixed: []string{},
			Remediations: []Remediation{}}
		if v.CWE != nil {
			x.CWE = strings.TrimSpace(v.CWE.ID + " " + v.CWE.Name)
		}
		if x.Title == "" {
			for _, n := range v.Notes {
				if n.Category == "description" || n.Category == "summary" {
					x.Title = firstLine(n.Text)
					break
				}
			}
		}
		x.Affected = uniq(append(append(append([]string{}, v.ProductStatus.KnownAffected...), v.ProductStatus.FirstAffected...), v.ProductStatus.LastAffected...))
		x.Fixed = uniq(append(append([]string{}, v.ProductStatus.Fixed...), v.ProductStatus.FirstFixed...))
		for _, s := range v.Scores {
			if s.CVSSv3 != nil && (x.CVSS3 == nil || s.CVSSv3.BaseScore > *x.CVSS3) {
				f := s.CVSSv3.BaseScore
				x.CVSS3, x.CVSS3Vector = &f, s.CVSSv3.VectorString
			}
			if s.CVSSv4 != nil && (x.CVSS4 == nil || s.CVSSv4.BaseScore > *x.CVSS4) {
				f := s.CVSSv4.BaseScore
				x.CVSS4, x.CVSS4Vector = &f, s.CVSSv4.VectorString
			}
		}
		for _, r := range v.Remediations {
			x.Remediations = append(x.Remediations, Remediation{Category: r.Category, Details: strings.TrimSpace(r.Details), URL: r.URL,
				Products: r.ProductIDs})
		}
		for _, t := range v.Threats {
			if t.Category == "exploit_status" && mentionsKEV(t.Details) {
				x.KEV = true
			}
		}
		for _, r := range v.References {
			if strings.Contains(strings.ToLower(r.URL), "known-exploited-vulnerabilities") {
				x.KEV = true
			}
		}
		if x.CVE == "" && x.Title == "" {
			continue
		}
		a.Vulns = append(a.Vulns, x)
	}
	if len(a.Vulns) == 0 {
		return nil, invalid("the advisory %s lists no vulnerability", a.TrackingID)
	}
	sort.SliceStable(a.Products, func(i, j int) bool { return a.Products[i].ID < a.Products[j].ID })
	return a, nil
}

func mentionsKEV(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "known exploited") || strings.Contains(l, "kev catalog") || strings.Contains(l, "(kev)") || strings.Contains(l, "actively exploited") ||
		strings.Contains(l, "exploited in the wild")
}

func applyHelper(p *Product, h *csafHelper) {
	if h == nil {
		return
	}
	p.CPE, p.PURL, p.Models, p.SKUs = h.CPE, h.PURL, h.ModelNumbers, h.SKUs
	if p.Vendor == "" && p.CPE != "" {
		if c := ParseCPE(p.CPE); c != nil {
			p.Vendor = c.Vendor
		}
	}
}

// splitNameRange takes a range or a version off the end of a product name:
// "SCALANCE X-200 < V5.5.2", "Modicon M580 versions prior to V4.10".
func splitNameRange(p *Product) {
	n := p.Name
	low := strings.ToLower(n)
	for _, marker := range []string{" all versions", " versions prior to", " prior to", " before", " <=", " <", " >=", " v"} {
		i := strings.LastIndex(low, marker)
		if i <= 0 {
			continue
		}
		tail := strings.TrimSpace(n[i:])
		if r, ok := ParseRange(tail); ok {
			p.Product = strings.TrimSpace(n[:i])
			p.Range = &r
			return
		}
		if marker == " v" {
			if segs := ParseVersion(tail); hasNumber(segs) && !strings.ContainsAny(tail, " ") {
				p.Product = strings.TrimSpace(n[:i])
				p.Version = tail
				return
			}
		}
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\n"); i > 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:197] + "…"
	}
	return s
}

func uniq(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// CPE is a CPE 2.3 name's parts the matching uses.
type CPE struct {
	Part, Vendor, Product, Version string
}

// ParseCPE reads "cpe:2.3:h:siemens:s7-1500:-:*:…" and "cpe:/h:siemens:…".
func ParseCPE(s string) *CPE {
	s = strings.TrimSpace(strings.ToLower(s))
	var parts []string
	switch {
	case strings.HasPrefix(s, "cpe:2.3:"):
		parts = strings.Split(s[len("cpe:2.3:"):], ":")
	case strings.HasPrefix(s, "cpe:/"):
		parts = strings.Split(s[len("cpe:/"):], ":")
	default:
		return nil
	}
	c := &CPE{}
	get := func(i int) string {
		if i < len(parts) && parts[i] != "*" && parts[i] != "-" {
			return strings.ReplaceAll(parts[i], "\\", "")
		}
		return ""
	}
	c.Part, c.Vendor, c.Product, c.Version = get(0), get(1), get(2), get(3)
	if c.Vendor == "" {
		return nil
	}
	return c
}

// KEVCatalog is the CISA catalog of known exploited vulnerabilities.
type KEVCatalog struct {
	Title           string `json:"title"`
	CatalogVersion  string `json:"catalogVersion"`
	Vulnerabilities []struct {
		CVEID     string `json:"cveID"`
		DateAdded string `json:"dateAdded"`
		Vendor    string `json:"vendorProject"`
		Product   string `json:"product"`
	} `json:"vulnerabilities"`
}

// ParseKEV reads CISA's KEV catalog (JSON); ok is false when the document is
// not one.
func ParseKEV(raw []byte) (*KEVCatalog, bool) {
	var k KEVCatalog
	if err := json.Unmarshal(raw, &k); err != nil || k.CatalogVersion == "" || len(k.Vulnerabilities) == 0 {
		return nil, false
	}
	return &k, true
}

// Describe is a one-line summary of an advisory.
func (a *Advisory) Describe() string {
	return fmt.Sprintf("%s %s (%d vulnerabilities, %d products)", a.TrackingID, a.Title, len(a.Vulns), len(a.Products))
}
