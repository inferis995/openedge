package handlers

import (
	"strings"
	"testing"
)

// I due campi deprecati devono dire la stessa cosa di quelli attuali.
//
// Sono serviti per non rompere chi già li legge, e una compatibilità che
// diverge dall'originale è peggio di nessuna compatibilità: un client vecchio
// continua a funzionare mostrando un numero che non corrisponde più a niente,
// e nessuno se ne accorge finché qualcuno non confronta due schermate.
//
// Il calcolo sta in un solo posto (SecurityOverview.setChecks) proprio perché
// non possa divergere. Questo test è la prova che ci resti.
func TestTheDeprecatedFieldsMirrorTheCurrentOnes(t *testing.T) {
	for _, tc := range []struct {
		name string
		b    ScoreBreakdown
	}{
		{"tutto spento", ScoreBreakdown{}},
		{"tutto acceso", ScoreBreakdown{
			AuditLogging: true, RBACEnabled: true, BackupFresh: true, RateLimiting: true,
			MFAAnyAdmin: true, AccountLockoutActive: true, StrongPasswordPolicy: true, MQTTTLS: true,
		}},
		{"installazione tipica", ScoreBreakdown{
			AuditLogging: true, RBACEnabled: true, AccountLockoutActive: true, StrongPasswordPolicy: true,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o SecurityOverview
			o.setChecks(securityChecks(tc.b))

			if o.NIS2ChecksPassed != o.ChecksPassed {
				t.Errorf("nis2_checks_passed=%d ma checks_passed=%d: un client vecchio vedrebbe "+
					"un numero diverso da quello nuovo", o.NIS2ChecksPassed, o.ChecksPassed)
			}
			if o.NIS2ChecksTotal != o.ChecksEvaluated {
				t.Errorf("nis2_checks_total=%d ma checks_evaluated=%d", o.NIS2ChecksTotal, o.ChecksEvaluated)
			}
			if got := o.ChecksPassed + o.ChecksNotAssessed; got > len(o.Checks) {
				t.Errorf("i conteggi superano il numero di controlli: %d su %d", got, len(o.Checks))
			}
		})
	}
}

// Il denominatore non deve mai tornare a essere dodici.
//
// Prima lo era, e cinque di quei dodici erano true a codice: la frazione
// mostrata all'utente conteneva punti assegnati senza aver guardato niente, e
// tre punti irraggiungibili per costruzione. Se qualcuno rimette una costante
// al posto di una misura, questo test lo dice.
func TestOnlyMeasuredChecksAreCounted(t *testing.T) {
	// Con tutto spento, nessun controllo misurato può risultare superato.
	var off SecurityOverview
	off.setChecks(securityChecks(ScoreBreakdown{}))
	if off.ChecksPassed != 0 {
		t.Errorf("con ogni misura a false, %d controlli risultano comunque superati: "+
			"sono costanti, non misure", off.ChecksPassed)
	}

	// Con tutto acceso, i controlli misurati passano tutti e quelli
	// organizzativi restano non valutati — non diventano superati.
	var on SecurityOverview
	on.setChecks(securityChecks(ScoreBreakdown{
		AuditLogging: true, RBACEnabled: true, BackupFresh: true, RateLimiting: true,
		MFAAnyAdmin: true, AccountLockoutActive: true, StrongPasswordPolicy: true, MQTTTLS: true,
	}))
	if on.ChecksPassed != on.ChecksEvaluated {
		t.Errorf("con ogni misura a true, %d/%d superati: qualche controllo misurato "+
			"non segue lo stato della piattaforma", on.ChecksPassed, on.ChecksEvaluated)
	}
	if on.ChecksNotAssessed == 0 {
		t.Error("nessun controllo risulta non valutato: le misure organizzative sono " +
			"tornate a dichiararsi superate")
	}
	if on.ChecksEvaluated == len(on.Checks) {
		t.Errorf("tutti i %d controlli risultano valutati — il software non può "+
			"accertare gestione del rischio, incidenti, catena di fornitura, "+
			"crittografia, vulnerabilità e protezione dati", len(on.Checks))
	}
}

// Ogni voce del Security Center deve avere il testo del proprio verdetto.
//
// Il difetto era questo: la riga della sicurezza di rete diceva "MQTT non
// cifrato (TLS assente)" accanto a una spunta verde ogni volta che il TLS era
// attivo, perché il dettaglio era una costante indipendente dall'esito.
func TestEachComplianceDetailFollowsItsVerdict(t *testing.T) {
	fail := complianceChecks(false, false, false, "MFA non attivato su nessun admin", nil)
	pass := complianceChecks(true, true, true, "2 admin con MFA abilitato", nil)

	byID := func(list []ComplianceCheck, id string) ComplianceCheck {
		t.Helper()
		for _, c := range list {
			if c.ID == id {
				return c
			}
		}
		t.Fatalf("controllo %q sparito dall'elenco", id)
		return ComplianceCheck{}
	}

	for _, id := range []string{"business_continuity", "network_security", "mfa"} {
		f, p := byID(fail, id), byID(pass, id)
		if f.State != checkFail {
			t.Errorf("%s: con la misura a false lo stato è %q, non %q", id, f.State, checkFail)
		}
		if p.State != checkPass {
			t.Errorf("%s: con la misura a true lo stato è %q, non %q", id, p.State, checkPass)
		}
		if f.Detail == p.Detail {
			t.Errorf("%s: stesso dettaglio in entrambi i rami (%q) — è la costante che "+
				"faceva dire \"TLS assente\" accanto a una spunta verde", id, f.Detail)
		}
	}

	// E il campo deprecato deve seguire lo stato, in ogni voce.
	for _, list := range [][]ComplianceCheck{fail, pass} {
		for _, c := range list {
			if want := c.State == checkPass; c.Passed != want {
				t.Errorf("%s: passed=%v ma state=%q", c.ID, c.Passed, c.State)
			}
		}
	}
}

// Le misure organizzative dicono che cosa risulta nei moduli
// dell'organizzazione, e restano "non valutate" qualunque cosa risulti: un
// registro pieno non prova che la misura sia adeguata, uno vuoto non prova
// che manchi.
func TestOrganizationalMeasuresTellWhatTheModulesHold(t *testing.T) {
	ids := []string{"risk_management", "incident_handling", "supply_chain", "vulnerability_mgmt"}
	read := func(edge edgeFacts) *measureFacts {
		edge.State = registerRead
		return &measureFacts{
			Risk:      riskFacts{State: registerRead, Scenarios: 7, Draft: 2},
			Incidents: incidentFacts{State: registerRead, Open: 2, Overdue: 1},
			Assets:    assetFacts{State: registerRead, Assets: 40, Advisories: 3, ToAssess: 5, Confirmed: 1},
			Edge:      edge,
		}
	}
	for _, tc := range []struct {
		name  string
		facts *measureFacts
		want  map[string]string // un pezzo del testo
		links map[string]string // la pagina ("" nessuna)
	}{
		{"piattaforma, nessuna organizzazione", nil,
			map[string]string{"risk_management": "organizzazione per organizzazione", "incident_handling": "Incidenti NIS2", "supply_chain": "Flotta"},
			map[string]string{"risk_management": "", "incident_handling": "", "supply_chain": linkFleet, "vulnerability_mgmt": ""}},
		{"moduli spenti", &measureFacts{Edge: edgeFacts{State: registerRead}},
			map[string]string{"risk_management": "non è attivo", "incident_handling": "non è attivo", "supply_chain": "nessuna scatola edge registrata", "vulnerability_mgmt": "non è attivo"},
			map[string]string{"risk_management": "", "incident_handling": "", "supply_chain": linkEdge, "vulnerability_mgmt": ""}},
		{"registri pieni", read(edgeFacts{Boxes: 3, Silent: 1, Other: 1, Latest: "3.2.0"}),
			map[string]string{"risk_management": "7 scenari di rischio OT registrati, 2 ancora in bozza",
				"incident_handling":  "2 incidenti aperti nel registro, 1 scadenza di notifica superata",
				"supply_chain":       "3 scatole edge registrate, 1 con una versione diversa dall'ultima pubblicata (3.2.0), 1 senza versione dichiarata",
				"vulnerability_mgmt": "40 asset OT in inventario, 3 advisory importati, 5 vulnerabilità da verificare e 1 confermata"},
			map[string]string{"risk_management": linkRisk, "incident_handling": linkIncidents, "supply_chain": linkEdge, "vulnerability_mgmt": linkVulns}},
		{"registri attivi e vuoti", &measureFacts{Risk: riskFacts{State: registerRead}, Incidents: incidentFacts{State: registerRead},
			Assets: assetFacts{State: registerRead, Assets: 1}, Edge: edgeFacts{State: registerRead, Boxes: 1}},
			map[string]string{"risk_management": "nessuno scenario", "incident_handling": "nessun incidente aperto",
				"supply_chain": "nessuna versione pubblicata", "vulnerability_mgmt": "nessun advisory importato"}, nil},
		{"cifre non leggibili", &measureFacts{Risk: riskFacts{State: registerUnread}, Incidents: incidentFacts{State: registerUnread},
			Assets: assetFacts{State: registerUnread}, Edge: edgeFacts{State: registerUnread}},
			map[string]string{"risk_management": noFigures, "incident_handling": noFigures, "supply_chain": "non sono disponibili", "vulnerability_mgmt": noFigures},
			map[string]string{"incident_handling": linkIncidents}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := map[string]ComplianceCheck{}
			for _, c := range complianceChecks(true, true, true, "", tc.facts) {
				got[c.ID] = c
			}
			for _, id := range ids {
				c, ok := got[id]
				if !ok {
					t.Fatalf("%s sparita dall'elenco", id)
				}
				if c.State != checkNotAssessed || c.Passed {
					t.Errorf("%s: stato %q, passed=%v: una misura organizzativa non è mai superata né fallita", id, c.State, c.Passed)
				}
				if !strings.HasPrefix(c.Detail, organizational) || !strings.Contains(c.Detail, tc.want[id]) {
					t.Errorf("%s: %q non contiene %q", id, c.Detail, tc.want[id])
				}
				if want, ok := tc.links[id]; ok && c.Link != want {
					t.Errorf("%s: collegamento %q, atteso %q", id, c.Link, want)
				}
			}
		})
	}
}
