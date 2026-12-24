package nis2

// The significance helper: the criteria a security officer goes through to
// decide whether an incident is "significant" (Art. 23(3) NIS2), with the
// Italian baseline significant incidents (determinazione ACN 379907/2025,
// in force since 15 January 2026, which replaced 164179/2025) and the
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
	{Key: "acn_confidentiality", Group: "acn", Binding: true, Ref: "Determinazione ACN 379907/2025, all. 3 e 4, IS-1",
		Text: Text{"C'è evidenza della perdita di riservatezza, verso l'esterno, di dati digitali dell'organizzazione o sotto il suo controllo, anche parziale?",
			"Is there evidence of a loss of confidentiality, towards the outside, of digital data the entity owns or controls, even in part?"},
		Note: Text{"Incidente significativo di base IS-1. Conta anche se accidentale, per esempio per un guasto o un errore.",
			"Baseline significant incident IS-1. An accident counts too, such as a fault or a mistake."}},
	{Key: "acn_integrity", Group: "acn", Binding: true, Ref: "Determinazione ACN 379907/2025, all. 3 e 4, IS-2",
		Text: Text{"C'è evidenza della perdita di integrità, con impatto verso l'esterno, di dati digitali dell'organizzazione o sotto il suo controllo, anche parziale?",
			"Is there evidence of a loss of integrity, with an impact towards the outside, of digital data the entity owns or controls, even in part?"},
		Note: Text{"Incidente significativo di base IS-2.", "Baseline significant incident IS-2."}},
	{Key: "acn_service_levels", Group: "acn", Binding: true, Ref: "Determinazione ACN 379907/2025, all. 3 e 4, IS-3",
		Text: Text{"C'è evidenza della violazione dei livelli di servizio attesi dei servizi o delle attività dell'organizzazione?",
			"Is there evidence of a breach of the expected service levels of the entity's services or activities?"},
		Note: Text{"Incidente significativo di base IS-3. I livelli attesi li definisce l'organizzazione (misura DE.CM-01): si scrivono nelle impostazioni del modulo.",
			"Baseline significant incident IS-3. The entity defines the expected levels (measure DE.CM-01): they are written in the module's settings."}},
	{Key: "acn_essential_extra", Group: "acn", Binding: true, EssentialOnly: true, Ref: "Determinazione ACN 379907/2025, all. 4, IS-4",
		Text: Text{"C'è evidenza di un accesso non autorizzato, o con abuso dei privilegi concessi, a dati digitali dell'organizzazione o sotto il suo controllo, anche parziale?",
			"Is there evidence of an access, unauthorized or abusing the privileges granted, to digital data the entity owns or controls, even in part?"},
		Note: Text{"Incidente significativo di base IS-4, solo per i soggetti essenziali. Si giudica anche con i parametri definiti dall'organizzazione (misura DE.CM-01), per esempio un accesso da amministratore fuori orario.",
			"Baseline significant incident IS-4, essential entities only. It is judged on the entity's own parameters too (measure DE.CM-01), such as an administrator's access outside working hours."}},
	{Key: "ir_financial_threshold", Group: "ir2690", Binding: false, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)(a)",
		Text: Text{"Ha causato o può causare una perdita finanziaria diretta oltre 500 000 € o il 5 % del fatturato annuo (il minore dei due)?",
			"Has it caused, or could it cause, a direct financial loss above EUR 500 000 or 5 % of the annual turnover, whichever is lower?"},
		Note: Text{"Vincolante solo per i tipi di soggetto dell'art. 1 del regolamento: qui come guida.", "Binding only for the entity types of the regulation's Art. 1: guidance here."}},
	{Key: "ir_trade_secrets", Group: "ir2690", Binding: false, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)(b)",
		Text: Text{"Ha causato o può causare l'uscita di segreti commerciali (ricette, programmi delle macchine, disegni, formule)?",
			"Has it caused, or could it cause, the exfiltration of trade secrets (recipes, machine programs, drawings, formulas)?"},
		Note: Text{"Guida.", "Guidance."}},
	{Key: "ir_health", Group: "ir2690", Binding: false, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)(c) e (d)",
		Text: Text{"Ha causato o può causare la morte o un danno considerevole alla salute di persone (anche per effetto sull'impianto)?",
			"Has it caused, or could it cause, death or considerable damage to someone's health (through the plant too)?"},
		Note: Text{"Guida. Per un impianto industriale rilevante anche ai fini della sicurezza delle persone.", "Guidance. For an industrial plant, relevant to people's safety too."}},
	{Key: "ir_malicious_access", Group: "ir2690", Binding: false, Ref: "Reg. di esecuzione (UE) 2024/2690, art. 3(1)(e)",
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
