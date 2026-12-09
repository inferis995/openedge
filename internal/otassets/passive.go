package otassets

import "context"

// SourcePassive is what the passive IDS sensor saw on the wire (docs/modules/OT_IDS.md):
// addresses, MACs, the names a host gave in DHCP or LLDP, the protocols it
// answers. Trusted above Zeek's bare addresses, below a device's identity
// read on the wire by ICSNPP.
const SourcePassive = "passive"

func init() { Confidence[SourcePassive] = 50 }

// ApplyPassive merges a sensor's hosts into the inventory with the usual
// rules and adds its flows (no import: they are the sensor's), then links
// the flows to the assets.
func (s *Store) ApplyPassive(ctx context.Context, org int, obs []Observation, flows []*ZeekFlow, by string) (*ApplyStats, error) {
	st := &ApplyStats{}
	if len(obs) > 0 {
		in := make([]ApplyInput, len(obs))
		for i := range obs {
			obs[i].Source = SourcePassive
			in[i] = ApplyInput{Obs: obs[i]}
		}
		var err error
		if st, err = s.Apply(ctx, org, in, by); err != nil {
			return nil, err
		}
	}
	if len(flows) > 0 {
		if _, err := s.saveFlows(ctx, org, nil, flows); err != nil {
			return nil, err
		}
		if err := s.relinkFlows(ctx, org); err != nil {
			return nil, err
		}
	}
	return st, nil
}
