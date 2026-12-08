package otassets

import (
	"sort"
	"strings"
	"time"
)

// Observation is what one source saw of one asset.
type Observation struct {
	Source string
	// SourceRef tells the records of one source apart: "gateway:12",
	// "import:7", "identify:12/bacnet:1001".
	SourceRef  string
	Confidence int
	At         time.Time
	// Fields are mergeable fields (MergeFields) and their values.
	Fields    map[string]string
	Protocols []string
	Ports     []Port
	// Links the platform knows for sure (a gateway's device).
	GatewayID *int
	DeviceKey string
	SiteID    *int
	AreaID    *int
	// AssetID: the row of a file names the asset it is about.
	AssetID int64
	// Data is kept with the source, as seen.
	Data map[string]interface{}
	// OverwriteLocked: a person explicitly asked this import to replace
	// the values set by hand (the CSV commit's option).
	OverwriteLocked bool
	// NoCreate: the observation only updates an asset that exists.
	NoCreate bool
}

func (o *Observation) conf() int {
	if o.Confidence > 0 {
		return o.Confidence
	}
	return Confidence[o.Source]
}

// MergeResult says what a merge changed.
type MergeResult struct {
	Changed  []string
	Pending  []string
	Conflict bool
}

// Merge applies an observation to an asset:
//
//   - an empty value changes nothing;
//   - a locked field (set by a person) is not changed: a different value
//     is kept in Pending for a person to accept, unless the observation
//     carries OverwriteLocked (an import a person told to overwrite);
//   - an unlocked field takes the value when the observation's source is
//     at least as trusted as the one that set it, or is that same source
//     (a newer read of it);
//   - the name of an asset is replaced only when it was a bare address;
//   - protocols and ports are added, never removed.
//
//nolint:gocyclo // one rule after the other, as the comment lists them
func Merge(a *Asset, o *Observation) MergeResult {
	var res MergeResult
	if a.FieldSources == nil {
		a.FieldSources = map[string]FieldSource{}
	}
	if a.Pending == nil {
		a.Pending = map[string][]Pending{}
	}
	at := o.At
	if at.IsZero() {
		at = time.Now()
	}
	conf := o.conf()
	keys := make([]string, 0, len(o.Fields))
	for k := range o.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, f := range keys {
		v := strings.TrimSpace(o.Fields[f])
		if v == "" || !isMergeField(f) {
			continue
		}
		switch f {
		case "mac":
			if v = NormalizeMAC(v); v == "" {
				continue
			}
		case "ip":
			if v = NormalizeIP(v); v == "" {
				continue
			}
		case "role":
			if v = NormalizeRole(v); v == "" || v == "unknown" {
				continue
			}
		}
		cur := a.Get(f)
		if sameValue(f, cur, v) {
			// The same value seen again: the source is recorded when it is
			// more trusted than the one that set it.
			if fs, ok := a.FieldSources[f]; !ok || (!a.IsLocked(f) && conf > fs.Confidence) || fs.Source == o.Source {
				if !a.IsLocked(f) {
					a.FieldSources[f] = FieldSource{Source: o.Source, Confidence: conf, At: at}
				}
			}
			dropPending(a, f, o.Source)
			continue
		}
		if a.IsLocked(f) && !o.OverwriteLocked {
			addPending(a, f, Pending{Source: o.Source, Value: v, At: at})
			res.Pending = append(res.Pending, f)
			res.Conflict = true
			continue
		}
		if f == "name" && cur != "" && !nameIsAddress(a, cur) && !o.OverwriteLocked {
			// A name a source gave is kept: a later source's name does not
			// rename the asset under the user's eyes.
			if fs, ok := a.FieldSources[f]; ok && fs.Source != o.Source {
				continue
			}
		}
		if fs, ok := a.FieldSources[f]; ok && cur != "" && !o.OverwriteLocked && fs.Source != o.Source && fs.Confidence > conf {
			continue
		}
		a.Set(f, v)
		a.FieldSources[f] = FieldSource{Source: o.Source, Confidence: conf, At: at}
		if o.OverwriteLocked && o.Source == SourceCSV {
			// A person told the import to set it: it is theirs again.
			a.Lock(f)
		}
		dropPending(a, f, "")
		res.Changed = append(res.Changed, f)
	}
	for _, p := range o.Protocols {
		p = strings.ToLower(strings.TrimSpace(p))
		if p != "" && !contains(a.Protocols, p) {
			a.Protocols = append(a.Protocols, p)
			res.Changed = append(res.Changed, "protocols")
		}
	}
	sort.Strings(a.Protocols)
	for _, p := range o.Ports {
		if p.Port <= 0 || p.Port > 65535 {
			continue
		}
		if p.Transport == "" {
			p.Transport = "tcp"
		}
		if !hasPort(a.Ports, p) {
			a.Ports = append(a.Ports, p)
			res.Changed = append(res.Changed, "ports")
		} else if p.Service != "" {
			for i := range a.Ports {
				if a.Ports[i].Port == p.Port && a.Ports[i].Transport == p.Transport && a.Ports[i].Service == "" {
					a.Ports[i].Service = p.Service
				}
			}
		}
	}
	sort.Slice(a.Ports, func(i, j int) bool {
		if a.Ports[i].Port != a.Ports[j].Port {
			return a.Ports[i].Port < a.Ports[j].Port
		}
		return a.Ports[i].Transport < a.Ports[j].Transport
	})
	if o.GatewayID != nil && a.GatewayID == nil {
		a.GatewayID = o.GatewayID
		a.DeviceKey = o.DeviceKey
		res.Changed = append(res.Changed, "gateway_id")
	}
	if o.SiteID != nil && a.SiteID == nil {
		a.SiteID = o.SiteID
		res.Changed = append(res.Changed, "site_id")
	}
	if o.AreaID != nil && a.AreaID == nil {
		a.AreaID = o.AreaID
		res.Changed = append(res.Changed, "area_id")
	}
	if a.Name == "" {
		a.Name = defaultName(a)
	}
	if a.Role == "" {
		a.Role = "unknown"
	}
	if conf > a.Confidence {
		a.Confidence = conf
	}
	if a.LastSeen == nil || at.After(*a.LastSeen) {
		t := at
		a.LastSeen = &t
	}
	if a.FirstSeen == nil || at.Before(*a.FirstSeen) {
		t := at
		a.FirstSeen = &t
	}
	return res
}

func sameValue(f, a, b string) bool {
	switch f {
	case "mac", "vendor", "model", "hostname", "order_number", "cpe":
		return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
	}
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

func nameIsAddress(a *Asset, name string) bool {
	return name == a.IP || NormalizeIP(name) != "" || NormalizeMAC(name) != "" && strings.Count(name, ":") == 5
}

func defaultName(a *Asset) string {
	for _, v := range []string{a.Hostname, a.Model, a.IP, a.MAC} {
		if v != "" {
			return v
		}
	}
	return "asset"
}

func addPending(a *Asset, f string, p Pending) {
	list := a.Pending[f]
	for i := range list {
		if list[i].Source == p.Source {
			list[i] = p
			a.Pending[f] = list
			return
		}
	}
	a.Pending[f] = append(list, p)
}

// dropPending forgets a field's pending values: all of them (source ""),
// or one source's.
func dropPending(a *Asset, f, source string) {
	if source == "" {
		delete(a.Pending, f)
		return
	}
	list := a.Pending[f]
	out := list[:0]
	for _, p := range list {
		if p.Source != source {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		delete(a.Pending, f)
	} else {
		a.Pending[f] = out
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func hasPort(list []Port, p Port) bool {
	for _, x := range list {
		if x.Port == p.Port && x.Transport == p.Transport {
			return true
		}
	}
	return false
}

// FindAsset picks the asset an observation is about, in this order: the id
// the observation names; the gateway's device; the vendor's serial number;
// the MAC address; the IP address (when one asset only has it and its MAC
// does not contradict the observation's); for a file a person filled in,
// the exact name. Decommissioned assets are matched only by id, gateway or
// serial: an address handed on to a new device makes a new asset.
//
//nolint:gocyclo // the order of the rules is the point
func FindAsset(cands []*Asset, o *Observation) *Asset {
	if o.AssetID > 0 {
		for _, a := range cands {
			if a.ID == o.AssetID {
				return a
			}
		}
		return nil
	}
	if o.GatewayID != nil {
		for _, a := range cands {
			if a.GatewayID != nil && *a.GatewayID == *o.GatewayID && a.DeviceKey == o.DeviceKey {
				return a
			}
		}
	}
	serial := strings.TrimSpace(o.Fields["serial"])
	if serial != "" {
		vendor := normVendor(o.Fields["vendor"])
		for _, a := range cands {
			if a.Serial != "" && strings.EqualFold(a.Serial, serial) && (vendor == "" || normVendor(a.Vendor) == "" || normVendor(a.Vendor) == vendor) {
				return a
			}
		}
	}
	mac := NormalizeMAC(o.Fields["mac"])
	if mac != "" {
		for _, a := range cands {
			if a.Lifecycle != Decommissioned && a.MAC != "" && a.MAC == mac {
				return a
			}
		}
	}
	ip := NormalizeIP(o.Fields["ip"])
	if ip != "" {
		// Devices behind a router (BACnet MS/TP behind a BACnet/IP router)
		// share its address: among several, the one of the same kind — the
		// device itself (no device key) for a file or a log.
		var hit, sameKey *Asset
		n, nKey := 0, 0
		for _, a := range cands {
			if a.Lifecycle == Decommissioned || a.IP != ip {
				continue
			}
			if mac != "" && a.MAC != "" && a.MAC != mac {
				continue // another device has taken the address
			}
			if o.GatewayID != nil && a.GatewayID != nil && *a.GatewayID != *o.GatewayID && a.DeviceKey != o.DeviceKey {
				continue
			}
			hit = a
			n++
			if a.DeviceKey == o.DeviceKey {
				sameKey = a
				nKey++
			}
		}
		if n == 1 {
			return hit
		}
		if nKey == 1 {
			return sameKey
		}
	}
	if o.Source == SourceCSV {
		name := strings.TrimSpace(o.Fields["name"])
		if name != "" && ip == "" && mac == "" && serial == "" {
			for _, a := range cands {
				if strings.EqualFold(a.Name, name) {
					return a
				}
			}
		}
	}
	return nil
}
