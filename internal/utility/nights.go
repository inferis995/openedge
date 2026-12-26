package utility

import (
	"context"
	"database/sql"
	"slices"
	"time"

	"github.com/ralph/industrial-edge-middleware/internal/history"
)

// Nights says which nights of a district are to be worked out: the ones that
// have no figure yet, and those whose readings arrived late, a logger that
// sends in the morning what it kept or a gateway that comes back after days.
//
// The history does not say when a reading was written. What each day holds is
// remembered instead (history.DayMark), and a night is due again when a day it
// touches is not as it was. After a start all the last nights are due once.
type Nights struct {
	DB      *sql.DB
	History *history.Store
	// Back is for how many nights late readings are looked for, Every how
	// often a night that has its figure is worked out again while its days
	// go on changing.
	Back  int
	Every time.Duration

	looked map[nightKey]look
}

type nightKey struct {
	district int
	night    string
}

// look is what the days around a night held when it was worked out last, and
// whether it still waited for a meter that is silent (waitForOne).
type look struct {
	at      time.Time
	waiting bool
	marks   []tagDay
}

type tagDay struct {
	tag int
	history.DayMark
}

// NewNights looks a week back, and at most once an hour at a night that has
// its figure.
func NewNights(db *sql.DB, h *history.Store) *Nights {
	return &Nights{DB: db, History: h, Back: 7, Every: time.Hour, looked: map[nightKey]look{}}
}

// Due are a district's nights to be worked out now, the last one first. Asking
// takes them as done: one that has no figure yet is due again when something of
// it has changed, or after Again.
func (n *Nights) Due(ctx context.Context, d *District) ([]time.Time, error) {
	now := n.History.Now()
	var nights []time.Time
	for i := 0; i < n.Back; i++ {
		night := now.In(d.Location()).AddDate(0, 0, -i)
		if _, end := d.NightWindow(night); !now.Before(end) {
			nights = append(nights, night)
		}
	}
	if len(nights) == 0 {
		return nil, nil
	}
	first, _ := d.NightWindow(nights[len(nights)-1])
	stored, err := n.stored(ctx, d.ID, nights[len(nights)-1])
	if err != nil {
		return nil, err
	}
	marks, err := n.History.DayMarks(ctx, append(append([]int{}, d.Inputs...), d.Outputs...), first.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	var due []time.Time
	for _, night := range nights {
		key := nightKey{d.ID, night.Format(dayFormat)}
		here := around(marks, d, night)
		_, end := d.NightWindow(night)
		waiting := now.Sub(end) < waitForOne
		last, before := n.looked[key]
		same := (stored[key.night] || last.waiting == waiting) && slices.EqualFunc(last.marks, here, sameMark)
		if before && (same || stored[key.night] && now.Sub(last.at) < n.Every) {
			continue
		}
		n.looked[key] = look{now, waiting, here}
		due = append(due, night)
	}
	n.forget(d.ID, nights[len(nights)-1].Format(dayFormat))
	return due, nil
}

// Again makes a night due once more: something went wrong with it.
func (n *Nights) Again(d *District, night time.Time) {
	delete(n.looked, nightKey{d.ID, night.Format(dayFormat)})
}

// around are the marks of the days a night's figure comes from: the reading
// before it and the one after it count too.
func around(marks map[int][]history.DayMark, d *District, night time.Time) []tagDay {
	from, to := d.NightWindow(night)
	from, to = from.AddDate(0, 0, -1).UTC().Truncate(24*time.Hour), to.AddDate(0, 0, 1)
	var out []tagDay
	for _, id := range append(append([]int{}, d.Inputs...), d.Outputs...) {
		for _, m := range marks[id] {
			if !m.Day.Before(from) && m.Day.Before(to) {
				out = append(out, tagDay{id, m})
			}
		}
	}
	return out
}

func sameMark(a, b tagDay) bool { return a.tag == b.tag && a.Same(b.DayMark) }

// stored are the district's nights with a figure, from first on.
func (n *Nights) stored(ctx context.Context, district int, first time.Time) (map[string]bool, error) {
	rows, err := n.DB.QueryContext(ctx, `SELECT to_char(night, 'YYYY-MM-DD') FROM water_mnf WHERE district_id = $1 AND night >= $2::date`,
		district, first.Format(dayFormat))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var night string
		if err := rows.Scan(&night); err != nil {
			return nil, err
		}
		out[night] = true
	}
	return out, rows.Err()
}

// forget drops what is remembered of a district's nights before first.
func (n *Nights) forget(district int, first string) {
	for k := range n.looked {
		if k.district == district && k.night < first {
			delete(n.looked, k)
		}
	}
}
