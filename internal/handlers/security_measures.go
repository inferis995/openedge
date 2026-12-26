package handlers

import (
	"fmt"
	"log"

	"github.com/gin-gonic/gin"
	"github.com/ralph/industrial-edge-middleware/internal/middleware"
	"github.com/ralph/industrial-edge-middleware/internal/modules"
	"github.com/ralph/industrial-edge-middleware/internal/nis2"
)

// Che cosa OpenEdge sa delle misure organizzative di un'organizzazione.
//
// Quattro delle voci del Security Center riguardano aree in cui la piattaforma
// ha oggi un modulo: analisi del rischio, incidenti, asset e vulnerabilità,
// versioni dei componenti edge. Restano "non valutate", perché che il modulo
// sia attivo e che dentro ci siano dei dati non dice se la misura è adeguata;
// ma il testo accanto deve dire che cosa risulta davvero, non che la
// piattaforma non fa nulla in quell'area.

// registerState dice che cosa si sa del registro di un modulo.
type registerState int

const (
	registerOff    registerState = iota // il modulo non è attivo per l'organizzazione
	registerRead                        // cifre lette
	registerUnread                      // attivo, ma cifre non leggibili (o non da chi chiede)
)

type riskFacts struct {
	State            registerState
	Scenarios, Draft int
}

type incidentFacts struct {
	State         registerState
	Open, Overdue int
}

type assetFacts struct {
	State                                   registerState
	Assets, Advisories, ToAssess, Confirmed int
}

type edgeFacts struct {
	State registerState
	// Boxes registrate; Silent non hanno mai dichiarato una versione; Other
	// ne dichiarano una diversa da Latest, l'ultima versione stabile
	// pubblicata (vuota se non ne è stata pubblicata nessuna).
	Boxes, Silent, Other int
	Latest               string
}

// measureFacts sono i fatti di UNA organizzazione.
type measureFacts struct {
	Risk      riskFacts
	Incidents incidentFacts
	Assets    assetFacts
	Edge      edgeFacts
}

// itCount scrive un numero con il suo nome, al singolare o al plurale.
func itCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

const (
	linkRisk        = "/ot/risk"
	linkIncidents   = "/incidents"
	linkVulns       = "/ot/vulnerabilities"
	linkEdge        = "/settings/organization/edge"
	linkFleet       = "/settings/system/fleet"
	noFigures       = "le cifre del registro non sono disponibili"
	organizational  = "Misura organizzativa: "
	perOrganization = "; scegli un'organizzazione per vedere che cosa risulta"
)

// measureText rende il testo e il collegamento di una misura con un registro
// suo: spento, senza cifre, o con quello che è stato letto. Senza fatti
// (amministratore di piattaforma, nessuna organizzazione) dice solo dove la
// piattaforma tiene quei dati.
func measureText(known bool, st registerState, module, link, off, read string) (detail, page string) {
	switch {
	case !known:
		return organizational + "OpenEdge la segue nel modulo " + module + ", organizzazione per organizzazione" + perOrganization, ""
	case st == registerOff:
		return organizational + "il modulo " + module + " non è attivo; " + off, ""
	case st == registerUnread:
		return organizational + "modulo " + module + " attivo, ma " + noFigures, link
	default:
		return organizational + read, link
	}
}

func riskCheck(f *measureFacts) ComplianceCheck {
	var r riskFacts
	if f != nil {
		r = f.Risk
	}
	read := "modulo Analisi del rischio OT attivo, nessuno scenario di rischio registrato"
	if r.Scenarios > 0 {
		read = itCount(r.Scenarios, "scenario di rischio OT registrato", "scenari di rischio OT registrati")
		if r.Draft > 0 {
			read += fmt.Sprintf(", %d ancora in bozza", r.Draft)
		}
		read += "; l'adeguatezza dell'analisi e la politica aziendale non sono valutate"
	}
	detail, link := measureText(f != nil, r.State, "Analisi del rischio OT", linkRisk,
		"la piattaforma registra gli eventi, non l'analisi del rischio", read)
	c := notAssessed("risk_management", "Gestione del rischio", "Art. 21(2)(a)", detail)
	c.Link = link
	return c
}

func incidentCheck(f *measureFacts) ComplianceCheck {
	var i incidentFacts
	if f != nil {
		i = f.Incidents
	}
	read := "registro degli incidenti attivo, nessun incidente aperto"
	if i.Open > 0 {
		read = itCount(i.Open, "incidente aperto", "incidenti aperti") + " nel registro, "
		if i.Overdue > 0 {
			read += itCount(i.Overdue, "scadenza di notifica superata", "scadenze di notifica superate")
		} else {
			read += "nessuna scadenza di notifica superata"
		}
	}
	detail, link := measureText(f != nil, i.State, "Incidenti NIS2", linkIncidents,
		"gli incidenti non sono registrati nella piattaforma", read)
	c := notAssessed("incident_handling", "Gestione incidenti", "Art. 21(2)(b)", detail)
	c.Link = link
	return c
}

func vulnerabilityCheck(f *measureFacts) ComplianceCheck {
	var a assetFacts
	if f != nil {
		a = f.Assets
	}
	read := "inventario degli asset OT attivo ma vuoto"
	if a.Assets > 0 {
		read = itCount(a.Assets, "asset OT in inventario", "asset OT in inventario") + ", "
		if a.Advisories == 0 {
			read += "nessun advisory importato: le loro vulnerabilità non sono verificate"
		} else {
			read += itCount(a.Advisories, "advisory importato", "advisory importati") + ", " +
				itCount(a.ToAssess, "vulnerabilità da verificare", "vulnerabilità da verificare") + " e " +
				itCount(a.Confirmed, "confermata", "confermate")
		}
	}
	detail, link := measureText(f != nil, a.State, "Inventario asset OT e vulnerabilità", linkVulns,
		"gli asset dell'impianto e le loro vulnerabilità non sono seguiti", read)
	// Vale in ogni caso: l'inventario copre l'impianto, non il server su cui
	// gira OpenEdge.
	detail += ". Le vulnerabilità dell'installazione di OpenEdge (sistema operativo, container) non sono monitorate"
	c := notAssessed("vulnerability_mgmt", "Gestione vulnerabilità", "Art. 21(2)(e)", detail)
	c.Link = link
	return c
}

func supplyChainCheck(f *measureFacts) ComplianceCheck {
	const suppliers = "; la valutazione dei fornitori resta in capo all'azienda"
	c := notAssessed("supply_chain", "Sicurezza supply chain", "Art. 21(2)(d)", "")
	switch {
	case f == nil:
		c.Detail, c.Link = organizational+"le versioni delle scatole edge sono nella pagina Flotta"+suppliers, linkFleet
		return c
	case f.Edge.State != registerRead:
		c.Detail, c.Link = organizational+"le versioni delle scatole edge non sono disponibili"+suppliers, linkEdge
		return c
	case f.Edge.Boxes == 0:
		c.Detail, c.Link = organizational+"nessuna scatola edge registrata"+suppliers, linkEdge
		return c
	}
	e := f.Edge
	d := itCount(e.Boxes, "scatola edge registrata", "scatole edge registrate")
	switch {
	case e.Latest == "":
		d += ", nessuna versione pubblicata con cui confrontarle"
	case e.Other > 0:
		d += fmt.Sprintf(", %d con una versione diversa dall'ultima pubblicata (%s)", e.Other, e.Latest)
	case e.Silent < e.Boxes:
		d += fmt.Sprintf(", nessuna con una versione diversa dall'ultima pubblicata (%s)", e.Latest)
	}
	if e.Silent > 0 {
		d += fmt.Sprintf(", %d senza versione dichiarata", e.Silent)
	}
	c.Detail, c.Link = organizational+d+suppliers, linkEdge
	return c
}

// measureFacts legge i fatti di un'organizzazione. Una lettura fallita non
// diventa uno zero: "nessun incidente aperto" per un errore del database
// sarebbe peggio di "cifre non disponibili".
func (h *SecurityHandler) measureFacts(c *gin.Context, org int) *measureFacts {
	ctx := c.Request.Context()
	f := &measureFacts{Edge: edgeFacts{State: registerRead}}
	state := func(err error, what string) registerState {
		if err != nil {
			log.Printf("[SECURITY] %s of organization %d: %v", what, org, err)
			return registerUnread
		}
		return registerRead
	}
	if modules.Enabled(ctx, h.db, org, modules.OTRisk) {
		f.Risk.State = state(h.db.QueryRowContext(ctx,
			`SELECT count(*), count(*) FILTER (WHERE status = 'draft') FROM ot_risks WHERE org_id = $1`, org).
			Scan(&f.Risk.Scenarios, &f.Risk.Draft), "OT risks")
	}
	if modules.Enabled(ctx, h.db, org, modules.NIS2Incidents) {
		f.Incidents.State = state(h.incidentFacts(c, org, &f.Incidents), "incidents")
	}
	if modules.Enabled(ctx, h.db, org, modules.OTAssets) {
		// Le corrispondenze degli asset dismessi non aspettano più nessuno.
		f.Assets.State = state(h.db.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM ot_assets WHERE org_id = $1 AND lifecycle <> 'decommissioned'),
			(SELECT count(*) FROM ot_advisories WHERE org_id = $1),
			count(*) FILTER (WHERE m.status = 'suggested'), count(*) FILTER (WHERE m.status = 'confirmed')
			FROM ot_vuln_matches m JOIN ot_assets a ON a.id = m.asset_id AND a.org_id = m.org_id
			WHERE m.org_id = $1 AND a.lifecycle <> 'decommissioned'`, org).
			Scan(&f.Assets.Assets, &f.Assets.Advisories, &f.Assets.ToAssess, &f.Assets.Confirmed), "OT assets")
	}
	// Una versione può essere scritta con o senza la "v" davanti.
	f.Edge.State = state(h.db.QueryRowContext(ctx, `WITH latest AS (
			SELECT ltrim(version, 'v') AS v FROM edge_releases WHERE is_stable ORDER BY published_at DESC, id DESC LIMIT 1)
		SELECT count(*), count(*) FILTER (WHERE COALESCE(agent_version, '') = ''),
			count(*) FILTER (WHERE agent_version <> '' AND ltrim(agent_version, 'v') <> (SELECT v FROM latest)),
			COALESCE((SELECT v FROM latest), '')
		FROM edge_agents WHERE org_id = $1`, org).
		Scan(&f.Edge.Boxes, &f.Edge.Silent, &f.Edge.Other, &f.Edge.Latest), "edge versions")
	return f
}

// incidentFacts conta gli incidenti aperti (non le esercitazioni) e le loro
// scadenze di notifica superate, calcolate dal modulo stesso. Gli incidenti
// sono riservati: vale l'accesso del loro registro, non quello di questa
// pagina.
func (h *SecurityHandler) incidentFacts(c *gin.Context, org int, f *incidentFacts) error {
	ctx := c.Request.Context()
	st := &nis2.Store{DB: h.db}
	a := &nis2.Actor{Global: middleware.IsGlobalAdmin(c)}
	if m := claimsOf(c); m != nil {
		if id, ok := m["user_id"].(float64); ok {
			a.UserID = int(id)
		}
		a.Role, _ = m["role"].(string)
	}
	var home *int
	if o, ok := middleware.OrgIDFromJWT(c); ok {
		home = &o
	}
	if err := st.Access(ctx, org, a, home); err != nil {
		return err
	}
	drill := false
	list, err := st.List(ctx, org, nis2.Filter{Status: "open", Drill: &drill, Limit: 1000}, a)
	if err != nil {
		return err
	}
	f.Open = len(list)
	for i := range list {
		for _, d := range list[i].Deadlines {
			if d.Required && d.State == nis2.DeadlineOverdue {
				f.Overdue++
			}
		}
	}
	return nil
}
