package nis2

// The significance helper: the criteria a security officer goes through to
// decide whether an incident is "significant" (Art. 23(3) NIS2), with the
// Italian baseline significant incidents of the ACN determinations and the
// thresholds of Implementing Regulation (EU) 2024/2690 as guidance. The
// helper suggests; the person decides and the decision is recorded.

// Criterion is one question of the helper.
type Criterion struct {
	Key   string `json:"key"`
	Group string `json:"group"` // directive | acn | ir2690
	Text  Text   `json:"text"`
	Ref   string `json:"ref"`
	// Uncertain: the reference or its wording could not be checked
	// against the text in force ("da verificare").
	Uncertain bool `json:"uncertain,omitempty"`
	// Binding: false for guidance only (a regulation that binds other
	// entity types).
	Binding bool `json:"binding"`
	// EssentialOnly: applies to essential entities only.
	EssentialOnly bool `json:"essential_only,omitempty"`
	Note          Text `json:"note,omitempty"`
}

// Criteria are the helper's questions.
var Criteria = []Criterion{
	{Key: "op_disruption", Group: "directive", Binding: true, Ref: "Dir. (UE) 2022/2555, art. 23(3)(a)",
		Text: Text{"L'incidente ha causato o può causare una grave perturbazione operativa dei servizi dell'organizzazione?",
			"Has the incident caused, or is it capable of causing, severe operational disruption of the services?"}},
	{Key: "financial_loss", Group: "directive", Binding: true, Ref: "Dir. (UE) 2022/2555, art. 23(3)(a)",
		Text: Text{"Ha causato o può causare perdite finanziarie per l'organizzazione?", "Has it caused, or is it capable of causing, financial loss for the entity?"}},
	{Key: "third_party_damage", Group: "directive", Binding: true, Ref: "Dir. (UE) 2022/2555, art. 23(3)(b)",
		Text: Text{"Ha colpito o può colpire altre persone fisiche o giuridiche causando perdite materiali o immateriali considerevoli?",
			"Has it affected, or is it capable of affecting, other natural or legal persons by causing considerable material or non-material damage?"}},
	{Key: "acn_confidentiality", Group: "acn", Binding: true, Uncertain: true, Ref: "Determinazione ACN 164179/2025, all. 3–4, IS-1 (da verificare)",
		Text: Text{"C'è evidenza di perdita di riservatezza, verso l'esterno, di dati digitali dell'organizzazione o sotto il suo controllo?",
			"Is there evidence of a loss of confidentiality, towards the outside, of digital data owned or controlled by the entity?"},
		Note: Text{"Incidente significativo di base IS-1: testo vigente da verificare sugli allegati.", "Baseline significant incident IS-1: verify the wording in force on the annexes."}},
	{Key: "acn_integrity", Group: "acn", Binding: true, Uncertain: true, Ref: "Determinazione ACN 164179/2025, all. 3–4, IS-2 (da verificare)",
		Text: Text{"C'è evidenza di perdita di integrità, con impatto verso l'esterno, di dati dell'organizzazione o sotto il suo controllo?",
			"Is there evidence of a loss of integrity, with an impact towards the outside, of data owned or controlled by the entity?"},
		Note: Text{"Incidente significativo di base IS-2: testo vigente da verificare.", "Baseline significant incident IS-2: verify the wording in force."}},
	{Key: "acn_service_levels", Group: "acn", Binding: true, Uncertain: true, Ref: "Determinazione ACN 164179/2025, all. 3–4, IS-3 (da verificare)",
		Text: Text{"C'è evidenza di violazione dei livelli di servizio attesi dei servizi o delle attività (definiti dall'organizzazione secondo le misure di base)?",
			"Is there evidence of a breach of the expected service levels of the services or activities (as the entity defined them under the baseline measures)?"},
		Note: Text{"Incidente significativo di base IS-3; i livelli attesi sono quelli definiti dal soggetto (misura DE.CM-01). Da verificare.", "Baseline significant incident IS-3; the expected levels are the entity's own (measure DE.CM-01). To verify."}},
	{Key: "acn_essential_extra", Group: "acn", Binding: true, Uncertain: true, EssentialOnly: true, Ref: "Determinazione ACN 164179/2025, all. 4, IS-4 (da verificare)",
		Text: Text{"Solo soggetti essenziali: si è verificato un ulteriore incidente significativo di base previsto dall'allegato 4 (es. accesso non autorizzato o abuso di privilegi)?",
			"Essential entities only: has a further baseline significant incident of annex 4 occurred (e.g. unauthorized access or abuse of privileges)?"},
		Note: Text{"Contenuto di IS-4 non verificato: leggere l'allegato 4 vigente.", "IS-4 wording not verified: read annex 4 in force."}},
	{Key: "ir_financial_threshold", Group: "ir2690", Binding: false, Uncertain: true, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)(a)",
		Text: Text{"Perdita finanziaria diretta oltre 500 000 € o il 5 % del fatturato annuo (il minore dei due)?",
			"Direct financial loss above EUR 500 000 or 5 % of the annual turnover, whichever is lower?"},
		Note: Text{"Vincolante solo per i tipi di soggetto dell'art. 1 del regolamento: qui come guida. Soglie da verificare.", "Binding only for the entity types of the regulation's Art. 1: guidance here. Thresholds to verify."}},
	{Key: "ir_health", Group: "ir2690", Binding: false, Uncertain: true, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)",
		Text: Text{"Ha causato o può causare la morte o un danno considerevole alla salute di persone (anche per effetto sull'impianto)?",
			"Has it caused, or could it cause, death or considerable damage to someone's health (through the plant too)?"},
		Note: Text{"Guida. Per un impianto industriale rilevante anche ai fini della sicurezza delle persone.", "Guidance. For an industrial plant, relevant to people's safety too."}},
	{Key: "ir_malicious_access", Group: "ir2690", Binding: false, Uncertain: true, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)",
		Text: Text{"C'è stato un accesso non autorizzato riuscito, sospettato malevolo, capace di causare una grave perturbazione operativa?",
			"Was there a successful, suspectedly malicious, unauthorized access capable of causing severe operational disruption?"},
		Note: Text{"Guida.", "Guidance."}},
}

// Answers values of the helper.
const (
	AnsYes     = "yes"
	AnsNo      = "no"
	AnsUnknown = "unknown"
)

// Suggestion is the helper's reading of the answers.
type Suggestion struct {
	// Verdict: significant | not_significant | to_assess.
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
	Unknown []string `json:"unknown"`
}

// Suggest reads the answers: a "yes" to a binding criterion suggests
// significant; any "unknown" left among them asks to keep assessing (the
// clock runs meanwhile); guidance criteria count as reasons, never alone.
// essential says whether the entity is essential (criteria for essential
// entities only are skipped otherwise).
func Suggest(answers map[string]string, essential bool) Suggestion {
	s := Suggestion{Reasons: []string{}, Unknown: []string{}}
	guidanceYes := false
	for _, c := range Criteria {
		if c.EssentialOnly && !essential {
			continue
		}
		v := answers[c.Key]
		switch v {
		case AnsYes:
			if c.Binding {
				s.Reasons = append(s.Reasons, c.Key)
			} else {
				guidanceYes = true
				s.Reasons = append(s.Reasons, c.Key)
			}
		case AnsNo:
		default:
			if c.Binding {
				s.Unknown = append(s.Unknown, c.Key)
			}
		}
	}
	bindingYes := false
	for _, k := range s.Reasons {
		for _, c := range Criteria {
			if c.Key == k && c.Binding {
				bindingYes = true
			}
		}
	}
	switch {
	case bindingYes:
		s.Verdict = "significant"
	case len(s.Unknown) > 0 || guidanceYes:
		s.Verdict = "to_assess"
	default:
		s.Verdict = "not_significant"
	}
	return s
}
