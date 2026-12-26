package occupancy

import (
	"math"
	"sort"
	"time"
)

// Value is a source's current value, as read from its tag.
type Value struct {
	Value float64
	OK    bool
}

// Combine makes a space's raw signal and count from its sources' values and
// whether a booking holds it now. A presence point says occupied; a count
// says how many (the highest of the counts, or their sum). A space without
// any source is occupied while booked. ok is false when no source
// answered (the state is then held).
func Combine(sp *Space, values map[int]Value, booked bool) (raw bool, count int, ok bool) {
	if !sp.HasSensors() {
		return booked, 0, true
	}
	var c float64
	for i := range sp.Sources {
		src := &sp.Sources[i]
		v, has := values[src.TagID]
		if !has || !v.OK {
			continue
		}
		ok = true
		if !src.IsCount() {
			if (v.Value != 0) != src.Invert {
				raw = true
			}
			continue
		}
		n := math.Max(0, v.Value*src.Scale)
		if sp.CountMode == CountSum {
			c += n
		} else if n > c {
			c = n
		}
	}
	count = int(math.Round(c))
	if count > 0 {
		raw = true
	}
	return raw, count, ok
}

// Step moves a space's state on, in place: the raw signal must hold for the
// on delay before the space is occupied, and for the off delay before it is
// vacant again. It says whether the space just became occupied or vacant.
func Step(st *State, raw bool, count int, booked bool, now time.Time, on, off time.Duration) bool {
	if st.RawSince.IsZero() || raw != st.Raw {
		st.Raw, st.RawSince = raw, now
	}
	if st.Since.IsZero() {
		st.Since = now
	}
	st.Count, st.Booked, st.Stale, st.UpdatedAt = count, booked, false, now
	held := now.Sub(st.RawSince)
	switch {
	case raw && !st.Occupied && held >= on:
		st.Occupied, st.Since = true, now
		return true
	case !raw && st.Occupied && held >= off:
		st.Occupied, st.Since = false, now
		return true
	}
	return false
}

// ---- analytics -------------------------------------------------------------

// HourRow is one space's hour of state: how long it was observed,
// occupied, booked, the people-seconds and the highest count.
type HourRow struct {
	Hour      time.Time `json:"hour"`
	ObservedS float64   `json:"observed_s"`
	OccupiedS float64   `json:"occupied_s"`
	CountS    float64   `json:"count_s"`
	BookedS   float64   `json:"booked_s"`
	// BookedVacantS is booked time with nobody there (a no-show).
	BookedVacantS float64 `json:"booked_vacant_s"`
	MaxCount      int     `json:"max_count"`
}

// Utilization is a space over a period.
type Utilization struct {
	SpaceID   int     `json:"space_id"`
	Name      string  `json:"name"`
	Capacity  int     `json:"capacity"`
	ObservedH float64 `json:"observed_h"`
	OccupiedH float64 `json:"occupied_h"`
	// OccupancyPct is the share of the observed time the space was occupied.
	OccupancyPct float64 `json:"occupancy_pct"`
	// WorkOccupancyPct is the same over the working hours only (Monday to
	// Friday, 08:00–19:00 on the site's clock): what "under-used" is
	// judged on.
	WorkOccupancyPct float64 `json:"work_occupancy_pct"`
	// AvgCount is the average number of people while occupied.
	AvgCount    float64  `json:"avg_count"`
	PeakCount   int      `json:"peak_count"`
	PeakUtilPct *float64 `json:"peak_util_pct"`
	// AvgUtilPct is the average count while occupied against capacity.
	AvgUtilPct  *float64 `json:"avg_util_pct"`
	PersonHours float64  `json:"person_hours"`
	BookedH     float64  `json:"booked_h"`
	NoShowH     float64  `json:"no_show_h"`
	Underused   bool     `json:"underused"`
	// Heatmap is the occupancy % by weekday (Monday first) and hour of the
	// site's clock; null where the hour was never observed.
	Heatmap [7][24]*float64 `json:"heatmap"`
	// KWh is the space's meter's energy over the period; KWhPerOccupant is
	// it over the average number of people while occupied, and
	// KWhPerPersonHour over the people-hours.
	KWh              *float64 `json:"kwh,omitempty"`
	KWhPerOccupant   *float64 `json:"kwh_per_occupant,omitempty"`
	KWhPerPersonHour *float64 `json:"kwh_per_person_hour,omitempty"`
}

func pct(a, b float64) float64 {
	if b <= 0 {
		return 0
	}
	return math.Round(a/b*1000) / 10
}

func ptr(v float64) *float64 { return &v }

// IsWorkHour says whether an instant is in the working hours on loc's clock.
func IsWorkHour(t time.Time, loc *time.Location) bool {
	l := t.In(loc)
	wd := l.Weekday()
	return wd != time.Saturday && wd != time.Sunday && l.Hour() >= 8 && l.Hour() < 19
}

// Analyze works out a space's utilization from its hours.
func Analyze(sp *Space, rows []HourRow, loc *time.Location) Utilization {
	u := Utilization{SpaceID: sp.ID, Name: sp.Name, Capacity: sp.Capacity}
	var obs, occ, cnt, workObs, workOcc float64
	var heat, heatObs [7][24]float64
	for _, r := range rows {
		obs += r.ObservedS
		occ += r.OccupiedS
		cnt += r.CountS
		u.BookedH += r.BookedS / 3600
		u.NoShowH += r.BookedVacantS / 3600
		if r.MaxCount > u.PeakCount {
			u.PeakCount = r.MaxCount
		}
		l := r.Hour.In(loc)
		wd := (int(l.Weekday()) + 6) % 7
		heat[wd][l.Hour()] += r.OccupiedS
		heatObs[wd][l.Hour()] += r.ObservedS
		if IsWorkHour(r.Hour, loc) {
			workObs += r.ObservedS
			workOcc += r.OccupiedS
		}
	}
	u.ObservedH, u.OccupiedH = math.Round(obs/36)/100, math.Round(occ/36)/100
	u.OccupancyPct, u.WorkOccupancyPct = pct(occ, obs), pct(workOcc, workObs)
	u.PersonHours = math.Round(cnt/36) / 100
	if occ > 0 {
		u.AvgCount = math.Round(cnt/occ*100) / 100
	}
	// Occupied hours without a head in them: only presence is known there, not
	// how full the space was.
	if sp.Capacity > 0 && (u.PeakCount > 0 || occ == 0) {
		u.PeakUtilPct = ptr(pct(float64(u.PeakCount), float64(sp.Capacity)))
		u.AvgUtilPct = ptr(pct(u.AvgCount, float64(sp.Capacity)))
	}
	u.BookedH, u.NoShowH = math.Round(u.BookedH*100)/100, math.Round(u.NoShowH*100)/100
	u.Underused = workObs > 0 && u.WorkOccupancyPct < sp.UnderusedPct
	for d := 0; d < 7; d++ {
		for h := 0; h < 24; h++ {
			if heatObs[d][h] > 0 {
				u.Heatmap[d][h] = ptr(pct(heat[d][h], heatObs[d][h]))
			}
		}
	}
	return u
}

// WithEnergy adds the energy per occupant.
func (u *Utilization) WithEnergy(kwh float64) {
	u.KWh = ptr(math.Round(kwh*1000) / 1000)
	if u.AvgCount > 0 {
		u.KWhPerOccupant = ptr(math.Round(kwh/u.AvgCount*1000) / 1000)
	}
	if u.PersonHours > 0 {
		u.KWhPerPersonHour = ptr(math.Round(kwh/u.PersonHours*1000) / 1000)
	}
}

// SortUnderusedFirst orders spaces: under-used first, then by occupancy.
func SortUnderusedFirst(list []Utilization) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Underused != list[j].Underused {
			return list[i].Underused
		}
		return list[i].WorkOccupancyPct < list[j].WorkOccupancyPct
	})
}
