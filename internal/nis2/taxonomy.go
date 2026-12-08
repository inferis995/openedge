package nis2

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Text is a label in the two languages the product ships.
type Text struct {
	It string `json:"it"`
	En string `json:"en"`
}

// In picks the language.
func (t Text) In(lang string) string {
	if lang == "en" && t.En != "" {
		return t.En
	}
	if t.It == "" {
		return t.En
	}
	return t.It
}

// Category is a class of the incident taxonomy with its types.
type Category struct {
	Key         string `json:"key"`
	Name        Text   `json:"name"`
	Description Text   `json:"description,omitempty"`
	Types       []Type `json:"types"`
}

// Type is an incident type within a category.
type Type struct {
	Key  string `json:"key"`
	Name Text   `json:"name"`
}

// Taxonomy is how incidents are classified: categories with their types,
// and root causes.
type Taxonomy struct {
	Key        string     `json:"key"`
	Name       Text       `json:"name"`
	Source     string     `json:"source"`
	SourceURL  string     `json:"source_url,omitempty"`
	Note       Text       `json:"note"`
	Categories []Category `json:"categories"`
	RootCauses []Category `json:"root_causes"`
}

// DefaultTaxonomy is the shipped classification.
//
// Categories and types follow the Reference Security Incident Taxonomy
// (RSIT) maintained by the ENISA-hosted Reference Security Incident
// Taxonomy Working Group (derived from the eCSIRT.net taxonomy and
// presented in ENISA, "Reference Incident Classification Taxonomy — Task
// Force status and way forward", 2018). Keys are RSIT's own
// classification and type values; labels are ours. The RSIT revision
// mirrored here is marked "da verificare": check it against the
// repository before relying on a type's exact name.
//
// Root causes are the five root-cause categories ENISA uses in its annual
// incident reports (system failures, natural phenomena, human errors,
// malicious actions, third-party failures).
var DefaultTaxonomy = Taxonomy{
	Key:       "enisa-rsit",
	Name:      Text{It: "Tassonomia di riferimento ENISA (RSIT)", En: "ENISA reference taxonomy (RSIT)"},
	Source:    "ENISA, Reference Incident Classification Taxonomy (2018); Reference Security Incident Taxonomy Working Group (RSIT); ENISA annual incident reports (root causes)",
	SourceURL: "https://github.com/enisaeu/Reference-Security-Incident-Taxonomy-Task-Force",
	Note: Text{
		It: "Classi e tipi seguono la RSIT (chiavi originali, etichette nostre). Revisione della RSIT da verificare sul repository. Le cause sono le cinque categorie dei rapporti annuali ENISA sugli incidenti. L'organizzazione può sostituire la tassonomia (Impostazioni › Moduli › Incidenti NIS2).",
		En: "Classes and types follow RSIT (original keys, our labels). RSIT revision to verify on the repository. Root causes are the five categories of ENISA's annual incident reports. The organization may replace the taxonomy (Settings › Modules › NIS2 incidents).",
	},
	Categories: []Category{
		{Key: "abusive-content", Name: Text{"Contenuti abusivi", "Abusive content"},
			Types: []Type{{"spam", Text{"Spam", "Spam"}}, {"harmful-speech", Text{"Contenuti offensivi", "Harmful speech"}}, {"violence", Text{"Violenza", "Violence"}}}},
		{Key: "malicious-code", Name: Text{"Codice malevolo", "Malicious code"},
			Description: Text{"Ransomware, worm, trojan su server, HMI, stazioni di ingegneria", "Ransomware, worms, trojans on servers, HMIs, engineering workstations"},
			Types: []Type{{"infected-system", Text{"Sistema infetto (anche ransomware)", "Infected system (ransomware included)"}}, {"c2-server", Text{"Server di comando e controllo", "C2 server"}},
				{"malware-distribution", Text{"Distribuzione di malware", "Malware distribution"}}, {"malware-configuration", Text{"Configurazione di malware", "Malware configuration"}}}},
		{Key: "information-gathering", Name: Text{"Raccolta di informazioni", "Information gathering"},
			Types: []Type{{"scanner", Text{"Scansione", "Scanning"}}, {"sniffing", Text{"Intercettazione di traffico", "Sniffing"}}, {"social-engineering", Text{"Ingegneria sociale", "Social engineering"}}}},
		{Key: "intrusion-attempts", Name: Text{"Tentativi di intrusione", "Intrusion attempts"},
			Types: []Type{{"ids-alert", Text{"Allarme IDS / monitoraggio", "IDS / monitoring alert"}}, {"brute-force", Text{"Forza bruta sulle credenziali", "Brute force"}}, {"exploit", Text{"Sfruttamento di una vulnerabilità nota", "Exploit of a known vulnerability"}}}},
		{Key: "intrusions", Name: Text{"Intrusioni", "Intrusions"},
			Description: Text{"Accesso non autorizzato a sistemi IT/OT, anche da accesso remoto di fornitori; programma di un PLC modificato", "Unauthorized access to IT/OT systems, supplier remote access included; a PLC program modified"},
			Types: []Type{{"privileged-account-compromise", Text{"Account privilegiato compromesso", "Privileged account compromise"}},
				{"unprivileged-account-compromise", Text{"Account non privilegiato compromesso", "Unprivileged account compromise"}},
				{"application-compromise", Text{"Applicazione compromessa", "Application compromise"}}, {"system-compromise", Text{"Sistema compromesso", "System compromise"}},
				{"burglary", Text{"Effrazione fisica", "Burglary"}}}},
		{Key: "availability", Name: Text{"Disponibilità", "Availability"},
			Description: Text{"Fermo di servizi o impianti: DoS, sabotaggio, guasto, errore di configurazione", "Services or plants down: DoS, sabotage, outage, misconfiguration"},
			Types: []Type{{"dos", Text{"Denial of service", "Denial of service"}}, {"ddos", Text{"Distributed denial of service", "Distributed denial of service"}},
				{"misconfiguration", Text{"Errore di configurazione", "Misconfiguration"}}, {"sabotage", Text{"Sabotaggio", "Sabotage"}}, {"outage", Text{"Interruzione (senza dolo)", "Outage (no malice)"}}}},
		{Key: "information-content-security", Name: Text{"Sicurezza dei contenuti informativi", "Information content security"},
			Types: []Type{{"unauthorised-information-access", Text{"Accesso non autorizzato a informazioni", "Unauthorized access to information"}},
				{"unauthorised-information-modification", Text{"Modifica non autorizzata di informazioni (anche ricette, setpoint)", "Unauthorized modification of information (recipes, setpoints included)"}},
				{"data-loss", Text{"Perdita di dati", "Data loss"}}, {"data-leak", Text{"Fuga di dati", "Data leak"}}}},
		{Key: "fraud", Name: Text{"Frode", "Fraud"},
			Types: []Type{{"unauthorised-use-of-resources", Text{"Uso non autorizzato di risorse", "Unauthorized use of resources"}}, {"copyright", Text{"Violazione di diritti d'autore", "Copyright"}},
				{"masquerade", Text{"Sostituzione di identità", "Masquerade"}}, {"phishing", Text{"Phishing", "Phishing"}}}},
		{Key: "vulnerable", Name: Text{"Vulnerabilità", "Vulnerable"},
			Types: []Type{{"weak-crypto", Text{"Crittografia debole", "Weak cryptography"}}, {"ddos-amplifier", Text{"Amplificatore DDoS", "DDoS amplifier"}},
				{"potentially-unwanted-accessible", Text{"Servizio esposto non voluto", "Potentially unwanted accessible service"}},
				{"information-disclosure", Text{"Esposizione di informazioni", "Information disclosure"}}, {"vulnerable-system", Text{"Sistema vulnerabile", "Vulnerable system"}}}},
		{Key: "other", Name: Text{"Altro", "Other"},
			Types: []Type{{"undetermined", Text{"Non determinato", "Undetermined"}}, {"other", Text{"Altro", "Other"}}}},
		{Key: "test", Name: Text{"Test", "Test"}, Types: []Type{{"test", Text{"Test", "Test"}}}},
	},
	RootCauses: []Category{
		{Key: "system_failure", Name: Text{"Guasto di sistema", "System failure"}, Description: Text{"Hardware, software, procedure di sistema", "Hardware, software, system procedures"}},
		{Key: "natural_phenomena", Name: Text{"Fenomeni naturali", "Natural phenomena"}, Description: Text{"Incendio, alluvione, tempesta, terremoto", "Fire, flood, storm, earthquake"}},
		{Key: "human_error", Name: Text{"Errore umano", "Human error"}, Description: Text{"Errore di operatore, manutentore, fornitore", "Mistake of an operator, technician, supplier"}},
		{Key: "malicious_actions", Name: Text{"Azioni malevole", "Malicious actions"}, Description: Text{"Attacco informatico, sabotaggio, furto", "Cyber attack, sabotage, theft"}},
		{Key: "third_party_failure", Name: Text{"Guasto di terzi", "Third-party failure"}, Description: Text{"Fornitore di energia, rete, cloud, manutentore esterno", "Power, network, cloud provider, external maintainer"}},
	},
}

var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Validate checks a taxonomy an organization saves: keys, both
// languages, no duplicates, at least one category and one root cause.
func (t *Taxonomy) Validate() error {
	if len(t.Categories) == 0 || len(t.Categories) > 100 {
		return fmt.Errorf("taxonomy: 1 to 100 categories")
	}
	if len(t.RootCauses) == 0 || len(t.RootCauses) > 50 {
		return fmt.Errorf("taxonomy: 1 to 50 root causes")
	}
	seen := map[string]bool{}
	check := func(kind, key string, name Text) error {
		if !keyRe.MatchString(key) {
			return fmt.Errorf("taxonomy: %s key %q: lower-case letters, digits, '-' or '_'", kind, key)
		}
		if strings.TrimSpace(name.It) == "" || strings.TrimSpace(name.En) == "" {
			return fmt.Errorf("taxonomy: %s %q needs its name in Italian and English", kind, key)
		}
		if seen[kind+":"+key] {
			return fmt.Errorf("taxonomy: %s %q twice", kind, key)
		}
		seen[kind+":"+key] = true
		return nil
	}
	for _, c := range t.Categories {
		if err := check("category", c.Key, c.Name); err != nil {
			return err
		}
		for _, ty := range c.Types {
			if err := check("type "+c.Key, ty.Key, ty.Name); err != nil {
				return err
			}
		}
	}
	for _, r := range t.RootCauses {
		if err := check("root cause", r.Key, r.Name); err != nil {
			return err
		}
	}
	return nil
}

// Category returns a category by key.
func (t *Taxonomy) Category(key string) (*Category, bool) {
	for i := range t.Categories {
		if t.Categories[i].Key == key {
			return &t.Categories[i], true
		}
	}
	return nil, false
}

// RootCause returns a root cause by key.
func (t *Taxonomy) RootCause(key string) (*Category, bool) {
	for i := range t.RootCauses {
		if t.RootCauses[i].Key == key {
			return &t.RootCauses[i], true
		}
	}
	return nil, false
}

// TypeName names a type of a category.
func (c *Category) TypeName(key, lang string) string {
	for _, t := range c.Types {
		if t.Key == key {
			return t.Name.In(lang)
		}
	}
	return key
}

// ParseTaxonomy reads a stored taxonomy, or the default one.
func ParseTaxonomy(raw []byte) *Taxonomy {
	if len(raw) == 0 || string(raw) == "null" {
		t := DefaultTaxonomy
		return &t
	}
	var t Taxonomy
	if err := json.Unmarshal(raw, &t); err != nil || t.Validate() != nil {
		d := DefaultTaxonomy
		return &d
	}
	return &t
}
