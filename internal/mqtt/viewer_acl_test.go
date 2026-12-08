package mqtt

import (
	"sort"
	"strings"
	"testing"
)

// ── A model of how Mosquitto's dynamic-security plugin decides ────────────────
//
// For a client with one role: its ACLs of the asked type are tried from the
// highest priority down, and the first whose topic filter matches decides.
// When none matches, the broker's default decides — and the plugin's stock
// default ALLOWS receiving. The tests below run with that default, the
// unfavorable one, so a role is only isolated if it is isolated on its own.

func filterMatches(filter, topic string) bool {
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, part := range f {
		if part == "#" {
			return true
		}
		if i >= len(t) {
			return false
		}
		if part != "+" && part != t[i] {
			return false
		}
	}
	return len(f) == len(t)
}

func decide(acls []map[string]interface{}, aclType, topic string, stockDefault bool) bool {
	matching := make([]map[string]interface{}, 0, len(acls))
	for _, a := range acls {
		if a["acltype"] == aclType {
			matching = append(matching, a)
		}
	}
	sort.SliceStable(matching, func(i, j int) bool {
		return matching[i]["priority"].(int) > matching[j]["priority"].(int)
	})
	for _, a := range matching {
		if filterMatches(a["topic"].(string), topic) {
			return a["allow"].(bool)
		}
	}
	return stockDefault
}

// receives: would a message on topic be delivered to this client?
func receives(acls []map[string]interface{}, topic string) bool {
	return decide(acls, "publishClientReceive", topic, true)
}

// sends: may this client publish on topic?
func sends(acls []map[string]interface{}, topic string) bool {
	return decide(acls, "publishClientSend", topic, false)
}

var (
	acme = TenantScope{OrgID: 7, OrgName: "Acme Corp", SiteNames: []string{"Plant A"}, GatewayIDs: []int{70, 71}}
	// The neighbor: another organization on the same broker.
	beta = TenantScope{OrgID: 8, OrgName: "Beta", SiteNames: []string{"North"}, GatewayIDs: []int{80}}
)

// Topics that belong to Beta, one per kind of traffic the broker carries.
var betaTopics = []string{
	"uns/8/north/area/_unassigned/gw/temp",
	"uns/8/north/area/line-1/press/temp",
	"uns/8/north/area/line-1/press/temp/_meta",
	"uns/8/north/area/line-1/press/temp/_set",
	"uns/8/north/area/line-1/press/_meta",
	"uns/8/north/area/line-1/press/_events/alarm",
	"spBv1.0/org-8/DDATA/area-gw/dev",
	"spBv1.0/org-8/NBIRTH/area-gw",
	"spBv1.0/org-8/DCMD/area-gw/dev",
	"spBv1.0/DDATA/org-8/area-gw/dev",
	"sys/alarms/8/north/area/gw/temp",
	"sys/write/8/north/area/gw/temp",
	"sys/edge/8/ping",
	"sys/update/8",
	"sys/restart/8/box-1",
	"sys/health/80",
	"sys/health/8/80",
	"sys/command/reload/80",
	"sys/command/write/80",
	"sys/command/settings-reload/80",
	"sys/lorawan/down/80",
	"sys/bacnet/discover/80",
	"sys/bacnet/ack/80",
	"sys/bacnet/schedule/80",
	"sys/identify/80",
	"cmd/write/80",
	"cmd/write/result/80",
	"cmd/Beta/North/Area/GW/temp",
	"cmd/result/beta/north/area/gw/temp",
}

func roles(s TenantScope) map[string][]map[string]interface{} {
	return map[string][]map[string]interface{}{"edge": orgRoleACLs(s), "web UI viewer": uiViewerACLs(s)}
}

// The property the whole file is about: with Acme's credentials, nothing of
// Beta's is delivered and nothing can be published into Beta's topics — on a
// broker whose default lets everything through.
func TestATenantNeitherReadsNorWritesAnotherTenantsTopics(t *testing.T) {
	for name, acls := range roles(acme) {
		for _, topic := range betaTopics {
			if receives(acls, topic) {
				t.Errorf("%s role of org 7 RECEIVES %q, which belongs to org 8", name, topic)
			}
			if sends(acls, topic) {
				t.Errorf("%s role of org 7 may PUBLISH on %q, which belongs to org 8", name, topic)
			}
		}
	}
}

// The list above must really be Beta's traffic, or the test proves nothing:
// Beta's own edge role reaches every one of those topics.
func TestTheNeighborsTopicsAreRealTopics(t *testing.T) {
	edge := orgRoleACLs(beta)
	for _, topic := range betaTopics {
		if !receives(edge, topic) && !sends(edge, topic) && !sends(uiWriterACLs(beta.OrgID), topic) {
			t.Errorf("%q is not a topic of org 8 at all; the isolation test would pass on it vacuously", topic)
		}
	}
}

// An organization with no site yet has its Sparkplug group all the same (it
// is its id), and every Sparkplug grant names it: never a group wildcard.
func TestEverySparkplugGrantNamesTheOrganizationsGroup(t *testing.T) {
	bare := TenantScope{OrgID: 7, OrgName: "Acme Corp"}
	for name, acls := range roles(bare) {
		for _, topic := range betaTopics {
			if receives(acls, topic) || sends(acls, topic) {
				t.Errorf("%s role of an organization with no sites reaches %q", name, topic)
			}
		}
		for _, a := range acls {
			topic := a["topic"].(string)
			if a["allow"] != true || !strings.HasPrefix(topic, sparkplugNamespace+"/") || a["acltype"] == "subscribePattern" {
				continue
			}
			p := strings.Split(topic, "/")
			if p[1] != "org-7" && p[2] != "org-7" {
				t.Errorf("%s role grants %s on %q, not scoped to its group", name, a["acltype"], topic)
			}
		}
	}
	if !receives(uiViewerACLs(bare), "spBv1.0/org-7/NBIRTH/plc_70") {
		t.Error("an organization with no sites does not see its own edge nodes")
	}
}

// The group is the organization's id, not its name: two organizations whose
// names once made the same group ("acme" + site "a-b", "acme-a" + site "b")
// have nothing in common now, and a renamed organization keeps its grant.
func TestTheGroupIsTheOrganizationsIDNotItsName(t *testing.T) {
	one := TenantScope{OrgID: 1, OrgName: "acme", SiteNames: []string{"a-b"}}
	two := TenantScope{OrgID: 2, OrgName: "acme-a", SiteNames: []string{"b"}}
	if one.SparkplugGroup() == two.SparkplugGroup() {
		t.Fatal("two organizations share a group")
	}
	if receives(uiViewerACLs(one), "spBv1.0/org-2/DDATA/n_1/d") || receives(orgRoleACLs(one), "spBv1.0/org-2/DDATA/n_1/d") {
		t.Error("an organization reads another's Sparkplug data")
	}
	renamed := one
	renamed.OrgName = "Acme Renamed"
	if renamed.SparkplugGroup() != one.SparkplugGroup() {
		t.Error("a rename moved the group")
	}
}

// A Sparkplug host with the write grant sends commands (DCMD, NCMD) to its
// own organization's edge nodes and nobody else's; the read-only and edge
// roles send none (TestNoRoleCanIssueACommand).
func TestTheWriteGrantCommandsOnlyItsOwnEdgeNodes(t *testing.T) {
	w := uiWriterACLs(7)
	for _, topic := range []string{"spBv1.0/org-7/DCMD/plc_70/press", "spBv1.0/org-7/NCMD/plc_70"} {
		if !sends(w, topic) {
			t.Errorf("the write grant cannot send %q", topic)
		}
	}
	for _, topic := range []string{"spBv1.0/org-8/DCMD/plc_80/press", "spBv1.0/org-8/NCMD/plc_80",
		"spBv1.0/org-7/DDATA/plc_70/press", "spBv1.0/org-7/NBIRTH/plc_70", "spBv1.0/STATE/host"} {
		if sends(w, topic) {
			t.Errorf("the write grant may send %q", topic)
		}
	}
}

// No grant that delivers or publishes uses a wildcard where a tenant's
// identity belongs: the level after data/, cmd/, sys/<kind>/, the gateway id,
// or the Sparkplug group.
func TestNoGrantWildcardsTheTenantLevel(t *testing.T) {
	allowedPlus := map[string]bool{
		"sys/health/7/+": true, "sys/update/7/+": true, "sys/restart/7/+": true,
	}
	for name, acls := range roles(acme) {
		for _, a := range acls {
			topic := a["topic"].(string)
			if a["allow"] != true || a["acltype"] == "subscribePattern" {
				continue
			}
			// Below uns/7/ every level is the organization's own.
			if strings.Contains(topic, "+") && !allowedPlus[topic] && !strings.HasPrefix(topic, "uns/7/") {
				t.Errorf("%s role grants %s on %q: a single-level wildcard on a tenant level", name, a["acltype"], topic)
			}
			parts := strings.Split(topic, "/")
			if len(parts) <= 2 && strings.HasSuffix(topic, "#") {
				t.Errorf("%s role grants %s on %q: wider than any one tenant", name, a["acltype"], topic)
			}
		}
	}
}

// And the role still works for its owner: an edge publishes and receives its
// own traffic, a viewer receives its own data.
func TestATenantStillReachesItsOwnTopics(t *testing.T) {
	edge, viewer := orgRoleACLs(acme), uiViewerACLs(acme)
	for _, topic := range []string{
		"uns/7/plant-a/area/_unassigned/gw/temp",
		"uns/7/plant-a/area/line-1/press/temp/_meta",
		"uns/7/plant-a/area/line-1/press/_meta",
		"uns/7/plant-a/area/line-1/press/_events/alarm",
		"spBv1.0/org-7/DDATA/area-gw/dev",
		"sys/alarms/7/plant-a/area/gw/temp",
	} {
		if !receives(edge, topic) || !receives(viewer, topic) {
			t.Errorf("org 7 does not receive its own %q (edge %v, viewer %v)", topic, receives(edge, topic), receives(viewer, topic))
		}
	}
	for _, topic := range []string{
		"uns/7/plant-a/area/_unassigned/gw/temp",
		"uns/7/plant-a/area/line-1/press/temp",
		"spBv1.0/org-7/DDATA/area-gw/dev",
		"spBv1.0/DDATA/org-7/area-gw/dev",
		"sys/health/70",
		"sys/health/7/71",
		"cmd/write/result/71",
		"sys/edge/7/ping",
	} {
		if !sends(edge, topic) {
			t.Errorf("the edge of org 7 cannot publish its own %q — no gateway could report", topic)
		}
	}
	for _, topic := range []string{
		"sys/command/reload/70", "cmd/write/71", "sys/lorawan/down/70", "sys/bacnet/discover/70", "sys/bacnet/ack/70", "sys/bacnet/schedule/70", "sys/update/7", "sys/restart/7/box-1",
		"spBv1.0/org-7/DCMD/area-gw/dev", "sys/command/settings-reload",
	} {
		if !receives(edge, topic) {
			t.Errorf("the edge of org 7 does not receive the command %q addressed to it", topic)
		}
	}
}

// Commands travel core-api → edge only. Neither role may send one, to anybody,
// itself included: a DCMD or a cmd/write is a setpoint on a real machine.
func TestNoRoleCanIssueACommand(t *testing.T) {
	for name, acls := range roles(acme) {
		for _, topic := range []string{
			"spBv1.0/org-7/DCMD/area-gw/dev", "spBv1.0/org-7/NCMD/area-gw",
			"cmd/write/70", "sys/command/write/70", "sys/command/reload/70", "cmd/acme-corp/plant-a/area/gw/t",
			"sys/update/7", "sys/restart/7", "sys/bacnet/discover/70", "sys/bacnet/ack/70", "sys/bacnet/schedule/70",
		} {
			if sends(acls, topic) {
				t.Errorf("%s role of org 7 may publish the command %q", name, topic)
			}
		}
	}
}

// A browser identity cannot publish at all, whatever the scope.
func TestUIViewerCannotPublishAnything(t *testing.T) {
	for _, s := range []TenantScope{acme, {OrgID: 7, OrgName: "Acme Corp"}} {
		acls := uiViewerACLs(s)
		for _, a := range acls {
			if a["acltype"] == "publishClientSend" && a["allow"] == true {
				t.Errorf("the viewer role may PUBLISH on %q", a["topic"])
			}
		}
		if sends(acls, "uns/7/plant-a/area/_unassigned/gw/temp") {
			t.Error("the viewer can publish tag data")
		}
	}
}

// A name that is not one topic level must not become a grant: "+" would be
// every organization, "a/b" organization a's site b.
func TestUnsafeNamesAreNeverGranted(t *testing.T) {
	for _, name := range []string{"+", "#", "Beta/North", "$SYS"} {
		s := TenantScope{OrgID: 9, OrgName: name, SiteNames: []string{"x"}}
		for role, acls := range roles(s) {
			for _, topic := range betaTopics {
				if receives(acls, topic) || sends(acls, topic) {
					t.Errorf("org named %q: %s role reaches %q", name, role, topic)
				}
			}
		}
	}
	if TopicSafe("+") || TopicSafe("a/b") || TopicSafe("") || TopicSafe("$x") || !TopicSafe("Acme Corp") {
		t.Error("TopicSafe disagrees with the cases above")
	}
}

// The group is pinned to this organization, so "no wildcard" cannot be
// satisfied by granting nothing.
func TestTheGroupIsTheOrganizationsOwn(t *testing.T) {
	if got := acme.SparkplugGroup(); got != "org-7" {
		t.Fatalf("group %v, want org-7", got)
	}
	if !receives(uiViewerACLs(acme), "spBv1.0/org-7/DDATA/area-gw/dev") {
		t.Fatal("the viewer sees none of its own Sparkplug traffic")
	}
}

// Every role ends with the explicit deny: correct on a broker whose default
// allows everything, not only on ours.
func TestEveryRoleClosesItself(t *testing.T) {
	for name, acls := range roles(acme) {
		for _, typ := range []string{"publishClientSend", "publishClientReceive", "subscribePattern"} {
			found := false
			for _, a := range acls {
				if a["acltype"] == typ && a["topic"] == "#" && a["allow"] == false {
					found = true
				}
			}
			if !found {
				t.Errorf("%s role has no closing deny for %s", name, typ)
			}
		}
	}
}

// subscribes: may this client register a subscription with this filter?
// Mosquitto matches the subscription string against subscribePattern by
// coverage; for the exact grants the UNS uses, a plain match models it.
func subscribes(acls []map[string]interface{}, filter string) bool {
	return decide(acls, "subscribePattern", filter, false)
}

// The Unified Namespace: an organization's logins read their own tree only,
// and cannot even subscribe to another's.
func TestUNSReadingIsConfinedToTheOrganization(t *testing.T) {
	viewer := uiViewerACLs(acme)
	if !subscribes(viewer, "uns/7/#") {
		t.Error("a viewer cannot subscribe to its own tree")
	}
	for _, f := range []string{"uns/#", "uns/8/#", "uns/+/#", "#"} {
		if subscribes(viewer, f) {
			t.Errorf("a viewer of org 7 may subscribe to %q", f)
		}
	}
	if !receives(viewer, "uns/7/plant-a/area/line-1/press/temp") {
		t.Error("a viewer does not receive its own values")
	}
	if receives(viewer, "uns/8/north/area/line-1/press/temp") {
		t.Error("a viewer of org 7 receives org 8's values")
	}
	// Write requests are not a reader's to see.
	if receives(viewer, "uns/7/plant-a/area/line-1/press/temp/_set") {
		t.Error("a viewer receives the write requests")
	}
}

// What an edge may publish in the tree: values, and nothing the platform
// says (metadata, events, a machine's state), and never a write request.
func TestTheEdgePublishesValuesOnly(t *testing.T) {
	edge := orgRoleACLs(acme)
	for _, topic := range []string{
		"uns/7/plant-a/area/line-1/press/temp/_set",
		"uns/7/plant-a/area/line-1/press/temp/_meta",
		"uns/7/plant-a/area/line-1/press/_meta",
		"uns/7/plant-a/area/line-1/press/_state",
		"uns/7/plant-a/area/line-1/press/_oee",
		"uns/7/plant-a/area/line-1/press/_events/alarm",
		"uns/7/plant-a/area/_events/alarm",
		"uns/8/north/area/line-1/press/temp",
	} {
		if sends(edge, topic) {
			t.Errorf("the edge of org 7 may publish %q", topic)
		}
	}
}

// The write grant: write requests of its own organization, nothing else.
func TestTheWriterRequestsWritesOfItsOrganizationOnly(t *testing.T) {
	w := uiWriterACLs(7)
	if !sends(w, "uns/7/plant-a/area/line-1/press/temp/_set") {
		t.Error("the writer cannot request a write")
	}
	for _, topic := range []string{
		"uns/8/north/area/line-1/press/temp/_set",
		"uns/7/plant-a/area/line-1/press/temp",
		"uns/7/plant-a/area/line-1/press/temp/_meta",
		"cmd/write/70", "sys/write/7/x",
	} {
		if sends(w, topic) {
			t.Errorf("the writer may publish %q", topic)
		}
	}
	for _, a := range w {
		if a["acltype"] != "publishClientSend" {
			t.Errorf("the writer role grants %s on %v: it only adds a send", a["acltype"], a["topic"])
		}
	}
}
