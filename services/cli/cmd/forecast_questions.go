package cmd

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// Questions weeks ahead (docs/modules/FORECASTING.md): when a tag reaches a
// value, how much a counter or a meter totals in a period; and everything that
// is coming, which the plant's data says by itself.

var forecastUpcomingCmd = &cobra.Command{
	Use:   "upcoming",
	Short: "What is coming, soonest first: orders, maintenance, parts, alarms, energy, saved questions",
	Run:   runForecastUpcoming,
}

var forecastAskCmd = &cobra.Command{
	Use:   "ask",
	Short: "When will a tag reach a value? How much will a counter or a meter total?",
	Long: `Ask about the weeks ahead. The answer comes from the past days of the same
quantity: a likely date or amount, the range it falls in 8 times in 10, and how
far the same calculation was off on the past.

  openedge forecast ask --tag 120                      what can be asked of this tag
  openedge forecast ask --tag 120 --reach 10           when does it get to 10?
  openedge forecast ask --tag 88 --period month        how much by the end of the month?
  openedge forecast ask --meter 3 --cost --limit 2000  does the bill go over 2,000 this month?
  openedge forecast ask --meter 3 --from 2027-01-01 --to 2027-03-31
                                                       how much in a period, past or to come?
  openedge forecast ask --tag 120 --reach 10 --save --name "Order the salt" --notify

--save keeps the question: its answer stays up to date in "openedge forecast
questions list" and in the web UI, "Forecasts > Coming up"; "openedge forecast
upcoming" shows it while there is something on its way.`,
	Run: runForecastAsk,
}

var forecastQuestionsCmd = &cobra.Command{
	Use:   "questions",
	Short: "Saved questions about the weeks ahead: list, update, delete",
}

var forecastQuestionsListCmd = &cobra.Command{
	Use:   "list",
	Short: "Every saved question with its latest answer",
	Run:   runQuestionsList,
}

var forecastQuestionsUpdateCmd = &cobra.Command{
	Use:   "update",
	Short: "Change a saved question (its author or an admin); fields not given keep their value",
	Run:   runQuestionsUpdate,
}

var forecastQuestionsDeleteCmd = &cobra.Command{
	Use:   "delete",
	Short: "Delete a saved question (its author or an admin)",
	Run:   runQuestionsDelete,
}

var (
	fqID   int
	fqSave bool
)

// questionFlags maps the flags of a question to the fields of the API.
var questionFlags = map[string]string{
	"tag": "tag_id", "meter": "meter_id", "reach": "target", "limit": "target", "direction": "direction",
	"keep-jumps": "keep_jumps", "period": "period", "from": "from", "to": "to",
	"name": "name", "notify": "notify", "notify-days": "notify_days",
}

func init() {
	for _, c := range []*cobra.Command{forecastAskCmd, forecastQuestionsUpdateCmd} {
		f := c.Flags()
		f.Int("tag", 0, "Tag ID")
		f.Int("meter", 0, "Energy meter ID")
		f.Float64("reach", 0, "When does the tag get to this value?")
		f.String("direction", "", "Reach it going up or down (default: from where the value is now)")
		f.Bool("keep-jumps", false, "Count sudden jumps (refills, resets) as part of how the tag moves")
		f.String("period", "", "How much in this week, month, quarter or year")
		f.String("from", "", "How much from this day (YYYY-MM-DD), past or to come…")
		f.String("to", "", "… to this day, included: within a year from now")
		f.Float64("limit", 0, "Limit the total should not exceed (0 = none)")
		f.Bool("cost", false, "What the meter costs, instead of how much it measures")
		f.String("name", "", "Name of the saved question")
		f.Bool("notify", false, "Notify the organization's alarm channels, once, when it gets close or over the limit")
		f.Int("notify-days", 7, "How many days before the date to notify (0–90)")
	}
	forecastAskCmd.Flags().BoolVar(&fqSave, "save", false, "Keep the question and its answer up to date")
	for _, c := range []*cobra.Command{forecastQuestionsUpdateCmd, forecastQuestionsDeleteCmd} {
		c.Flags().IntVar(&fqID, "id", 0, "Question ID (required)")
		_ = c.MarkFlagRequired("id")
	}
	forecastQuestionsCmd.AddCommand(forecastQuestionsListCmd, forecastQuestionsUpdateCmd, forecastQuestionsDeleteCmd)
	forecastCmd.AddCommand(forecastUpcomingCmd, forecastAskCmd, forecastQuestionsCmd)
}

const questionsPath = "/api/forecast/questions"

// outlookOut is an answer (internal/forecast.Outlook) without its chart.
type outlookOut struct {
	State         string     `json:"state"`
	Reason        string     `json:"reason,omitempty"`
	Current       *float64   `json:"current,omitempty"`
	At            *time.Time `json:"at,omitempty"`
	Target        *float64   `json:"target,omitempty"`
	Direction     string     `json:"direction,omitempty"`
	Probability   *float64   `json:"probability,omitempty"`
	LookAheadDays int        `json:"look_ahead_days,omitempty"`
	P10           *time.Time `json:"p10,omitempty"`
	P50           *time.Time `json:"p50,omitempty"`
	P90           *time.Time `json:"p90,omitempty"`
	PeriodStart   *time.Time `json:"period_start,omitempty"`
	PeriodEnd     *time.Time `json:"period_end,omitempty"`
	Q10           *float64   `json:"q10,omitempty"`
	Q50           *float64   `json:"q50,omitempty"`
	Q90           *float64   `json:"q90,omitempty"`
	Previous      *float64   `json:"previous,omitempty"`
	Partial       bool       `json:"partial,omitempty"`
	Trust         string     `json:"trust,omitempty"`
	TypicalError  *float64   `json:"typical_error,omitempty"`
	Tests         int        `json:"tests,omitempty"`
	HistoryDays   int        `json:"history_days"`
	NeededDays    int        `json:"needed_days,omitempty"`
	PerDay        *float64   `json:"per_day,omitempty"`
	Skipped       int        `json:"skipped,omitempty"`
	LastSkipped   *time.Time `json:"last_skipped,omitempty"`
	Times         int        `json:"times,omitempty"`
	EveryDays     *float64   `json:"every_days,omitempty"`
	Low           *float64   `json:"low,omitempty"`
	High          *float64   `json:"high,omitempty"`
}

type questionOut struct {
	ID         int         `json:"id,omitempty"`
	Name       string      `json:"name,omitempty"`
	Kind       string      `json:"kind"`
	TagID      *int        `json:"tag_id,omitempty"`
	MeterID    *int        `json:"meter_id,omitempty"`
	Metric     string      `json:"metric,omitempty"`
	Target     *float64    `json:"target,omitempty"`
	Direction  string      `json:"direction,omitempty"`
	KeepJumps  bool        `json:"keep_jumps,omitempty"`
	Period     string      `json:"period,omitempty"`
	From       string      `json:"from,omitempty"`
	To         string      `json:"to,omitempty"`
	Notify     bool        `json:"notify"`
	NotifyDays int         `json:"notify_days"`
	Author     string      `json:"author,omitempty"`
	Subject    string      `json:"subject"`
	Unit       string      `json:"unit"`
	Place      string      `json:"place,omitempty"`
	Answer     *outlookOut `json:"answer,omitempty"`
	AnsweredAt *time.Time  `json:"answered_at,omitempty"`
	// Note is what a change took away with it.
	Note string `json:"note,omitempty"`
}

type comingOut struct {
	Source    string                 `json:"source"`
	RefID     int64                  `json:"ref_id"`
	TagID     *int                   `json:"tag_id,omitempty"`
	MeterID   *int                   `json:"meter_id,omitempty"`
	Title     string                 `json:"title"`
	Subject   string                 `json:"subject,omitempty"`
	Place     string                 `json:"place,omitempty"`
	Unit      string                 `json:"unit,omitempty"`
	Kind      string                 `json:"kind"`
	Due       *time.Time             `json:"due,omitempty"`
	Earliest  *time.Time             `json:"earliest,omitempty"`
	Latest    *time.Time             `json:"latest,omitempty"`
	State     string                 `json:"state"`
	Trust     string                 `json:"trust,omitempty"`
	Attention bool                   `json:"attention,omitempty"`
	Facts     map[string]interface{} `json:"facts,omitempty"`
	Answer    *outlookOut            `json:"answer,omitempty"`
}

type askAboutOut struct {
	Subject     string   `json:"subject"`
	Place       string   `json:"place,omitempty"`
	Unit        string   `json:"unit"`
	TotalUnit   string   `json:"total_unit,omitempty"`
	Current     *float64 `json:"current,omitempty"`
	Low         *float64 `json:"low,omitempty"`
	High        *float64 `json:"high,omitempty"`
	HistoryDays int      `json:"history_days"`
	Recorded    bool     `json:"recorded"`
	CanReach    bool     `json:"can_reach"`
	CanTotal    bool     `json:"can_total"`
	Suggestions []struct {
		Why       string   `json:"why"`
		Kind      string   `json:"kind"`
		Target    *float64 `json:"target,omitempty"`
		Direction string   `json:"direction,omitempty"`
		Period    string   `json:"period,omitempty"`
		Metric    string   `json:"metric,omitempty"`
		Message   string   `json:"message,omitempty"`
		Severity  string   `json:"severity,omitempty"`
	} `json:"suggestions"`
}

// questionBody is what to send to ask or save a question: the fields given
// over the ones it has (cur, nil for a new one). The kind may be left out: a
// period, a meter or a limit is a total, a target alone is a value to reach.
// A total's target of 0 removes its limit.
func questionBody(cur *questionOut, given map[string]interface{}) (map[string]interface{}, error) {
	body, err := questionFields(cur)
	if err != nil {
		return nil, err
	}
	has := func(keys ...string) bool { return anyGiven(given, keys...) }
	if has("tag_id") {
		delete(body, "meter_id")
		delete(body, "metric")
	}
	if has("meter_id") {
		delete(body, "tag_id")
	}
	if cur != nil && ((has("tag_id") && !sameNumber(given["tag_id"], body["tag_id"])) || !cur.stillThatWay(given["target"])) {
		// The side it was reached from was about the other tag, or about a
		// target on the other side of where the value is: worked out again.
		delete(body, "direction")
	}
	for k, v := range given {
		if v == nil {
			delete(body, k)
			continue
		}
		body[k] = v
	}
	switch {
	case has("kind"):
	case has("period", "from", "to", "meter_id"):
		body["kind"] = "total"
	case cur == nil:
		body["kind"] = "reach"
	}
	if _, ok := given["target"]; !ok && cur.changesMeaning(body) {
		delete(body, "target")
	}
	if body["kind"] == "total" {
		forTotal(body)
		if has("from", "to") && !has("period") {
			body["period"] = "custom"
		}
	}
	return body, nil
}

// stillThatWay says whether a new target (nil: the same) is on the side the
// saved question was already looking to.
func (q *questionOut) stillThatWay(target interface{}) bool {
	if target == nil || q.Target == nil || sameNumber(target, *q.Target) {
		return true
	}
	to, ok := toFloat(target)
	if !ok || q.Answer == nil || q.Answer.Current == nil {
		return false
	}
	return (to < *q.Answer.Current) == (q.Direction == "down")
}

// droppedLimit is what to say when a change took the target away (it meant
// something else, or was in another unit) without anybody asking.
func (q *questionOut) droppedLimit(given, body map[string]interface{}) string {
	if _, ok := given["target"]; ok || q.Target == nil || body["target"] != nil {
		return ""
	}
	return "the target of " + amountText(q.Target, q.Unit) + " was removed, it meant something else: give a new one, or there is nothing to notify"
}

// changesMeaning says whether the target of the saved question means something else in
// the new one: a value to reach is not a limit, euros are not kWh.
func (q *questionOut) changesMeaning(body map[string]interface{}) bool {
	if q == nil {
		return false
	}
	metric, _ := body["metric"].(string)
	return body["kind"] != q.Kind || metric != q.Metric
}

// forTotal: a limit of 0 is no limit.
func forTotal(body map[string]interface{}) {
	if n, ok := toFloat(body["target"]); ok && n == 0 {
		delete(body, "target")
	}
}

func sameNumber(a, b interface{}) bool {
	x, ok1 := toFloat(a)
	y, ok2 := toFloat(b)
	return ok1 && ok2 && x == y
}

// anyGiven says whether one of the fields was given with a value of its own.
func anyGiven(given map[string]interface{}, keys ...string) bool {
	for _, k := range keys {
		if v, ok := given[k]; ok && v != nil && v != "" && v != 0 && v != 0.0 {
			return true
		}
	}
	return false
}

// questionFields are the fields of a saved question that can be sent back.
func questionFields(q *questionOut) (map[string]interface{}, error) {
	body := map[string]interface{}{}
	if q == nil {
		return body, nil
	}
	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	for _, k := range []string{"id", "author", "subject", "unit", "place", "answer", "answered_at", "note"} {
		delete(body, k)
	}
	return body, nil
}

func toFloat(v interface{}) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return n, err == nil
	}
	return 0, false
}

// questionGiven reads the question's flags that were set on the command line.
func questionGiven(cmd *cobra.Command) (map[string]interface{}, error) {
	f := cmd.Flags()
	given := map[string]interface{}{}
	for flag, field := range questionFlags {
		if !f.Changed(flag) {
			continue
		}
		switch f.Lookup(flag).Value.Type() {
		case "int":
			given[field], _ = f.GetInt(flag)
		case "float64":
			given[field], _ = f.GetFloat64(flag)
		case "bool":
			given[field], _ = f.GetBool(flag)
		default:
			given[field], _ = f.GetString(flag)
		}
	}
	if f.Changed("reach") && f.Changed("limit") {
		return nil, fmt.Errorf("--reach asks for a date, --limit for a total: give one")
	}
	if f.Changed("tag") && f.Changed("meter") {
		return nil, fmt.Errorf("give either --tag or --meter")
	}
	switch {
	case f.Changed("reach"):
		given["kind"] = "reach"
	case f.Changed("limit"), f.Changed("cost"):
		given["kind"] = "total"
	}
	if f.Changed("cost") {
		given["metric"] = "quantity"
		if on, _ := f.GetBool("cost"); on {
			given["metric"] = "cost"
		}
	}
	return given, nil
}

// savedQuestion finds a saved question by ID.
func savedQuestion(raw func(string) ([]byte, error), id int) (*questionOut, error) {
	data, err := raw(questionsPath)
	if err != nil {
		return nil, err
	}
	var all []questionOut
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, fmt.Errorf("unexpected questions answer: %w", err)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("there is no question %d in this organization", id)
}

type sender func(string, interface{}) ([]byte, error)

// saveQuestion creates a question (id 0) or changes one, keeping the fields
// not given. note is what the change took away with it.
func saveQuestion(raw func(string) ([]byte, error), post, put sender, id int, given map[string]interface{}) (saved []byte, note string, err error) {
	if id == 0 {
		body, bodyErr := questionBody(nil, given)
		if bodyErr != nil {
			return nil, "", bodyErr
		}
		saved, err = post(questionsPath, body)
		return saved, "", err
	}
	cur, err := savedQuestion(raw, id)
	if err != nil {
		return nil, "", err
	}
	body, err := questionBody(cur, given)
	if err != nil {
		return nil, "", err
	}
	saved, err = put(fmt.Sprintf("%s/%d", questionsPath, id), body)
	return saved, cur.droppedLimit(given, body), err
}

// previewQuestion asks without saving: a read, with the question in the query.
func previewQuestion(raw func(string) ([]byte, error), given map[string]interface{}) ([]byte, error) {
	body, err := questionBody(nil, given)
	if err != nil {
		return nil, err
	}
	v := url.Values{}
	for k, x := range body {
		if n, ok := toFloat(x); ok {
			x = strconv.FormatFloat(n, 'f', -1, 64)
		}
		v.Set(k, fmt.Sprint(x))
	}
	return raw(questionsPath + "/preview?" + v.Encode())
}

func suggestionsPath(tag, meter int) string {
	v := url.Values{}
	if tag != 0 {
		v.Set("tag_id", strconv.Itoa(tag))
	}
	if meter != 0 {
		v.Set("meter_id", strconv.Itoa(meter))
	}
	return questionsPath + "/suggestions?" + v.Encode()
}

func runForecastAsk(cmd *cobra.Command, _ []string) {
	given, err := questionGiven(cmd)
	if err != nil {
		PrintError("%v", err)
	}
	tag, _ := cmd.Flags().GetInt("tag")
	meter, _ := cmd.Flags().GetInt("meter")
	if tag == 0 && meter == 0 {
		PrintError("--tag or --meter is required")
	}
	c := GetClient()
	var raw []byte
	if !fqSave && given["target"] == nil && given["period"] == nil && given["from"] == nil && given["to"] == nil && given["metric"] == nil {
		if raw, err = c.RawGet(suggestionsPath(tag, meter)); err != nil {
			PrintError("%v", err)
		}
		printSuggestions(raw, tag, meter)
		return
	}
	if fqSave {
		raw, _, err = saveQuestion(c.RawGet, c.RawPost, nil, 0, given)
	} else {
		raw, err = previewQuestion(c.RawGet, given)
	}
	if err != nil {
		PrintError("%v", err)
	}
	printQuestion(raw, "")
}

func printSuggestions(raw []byte, tag, meter int) {
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return
	}
	var a askAboutOut
	if err := json.Unmarshal(raw, &a); err != nil {
		fmt.Println(string(raw))
		return
	}
	now := ""
	if a.Current != nil {
		now = "now " + amountText(a.Current, a.Unit) + ", "
	}
	fmt.Printf("%s%s%s (%s): %s%d days of history\n", ColorBold, a.Subject, ColorReset, orDash(a.Place), now, a.HistoryDays)
	switch {
	case !a.Recorded:
		fmt.Println("It keeps no history, and nothing can be predicted without it: turn it on in the tag's settings.")
		return
	case !a.CanReach && !a.CanTotal:
		fmt.Println("There is nothing to predict here: it takes numbers or on/off values.")
		return
	}
	about := fmt.Sprintf("--tag %d", tag)
	if meter != 0 {
		about = fmt.Sprintf("--meter %d", meter)
	}
	fmt.Println("You can ask:")
	if a.CanReach {
		fmt.Printf("  openedge forecast ask %s --reach VALUE\n", about)
	}
	if a.CanTotal {
		fmt.Printf("  openedge forecast ask %s --period week|month|quarter|year [--limit VALUE]\n", about)
	}
	for i := range a.Suggestions {
		s := &a.Suggestions[i]
		line := "  openedge forecast ask " + about
		if s.Kind == "reach" && s.Target != nil {
			line += " --reach " + strconv.FormatFloat(*s.Target, 'g', -1, 64)
		}
		if s.Direction != "" {
			line += " --direction " + s.Direction
		}
		if s.Period != "" {
			line += " --period " + s.Period
		}
		if s.Metric == "cost" {
			line += " --cost"
		}
		note := map[string]string{"alarm": "alarm limit", "empty": "empty", "full": "full"}[s.Why]
		if s.Message != "" {
			note += ": " + s.Message
		}
		if note != "" {
			line += "    # " + note
		}
		fmt.Println(line)
	}
}

func runForecastUpcoming(_ *cobra.Command, _ []string) {
	raw, err := GetClient().RawGet("/api/forecast/upcoming")
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return
	}
	var up struct {
		Items []comingOut `json:"items"`
	}
	if err := json.Unmarshal(raw, &up); err != nil {
		PrintError("unexpected answer: %v", err)
	}
	if len(up.Items) == 0 {
		fmt.Println("Nothing coming up for now.")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+"WHEN\tWHAT\tEXPECTED\tTRUST"+ColorReset)
	for i := range up.Items {
		c := &up.Items[i]
		when := dayOf(c.Due)
		if c.Attention {
			when = "! " + when
		}
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", when, comingTitle(c), comingText(c), orDash(c.Trust))
	}
	_ = w.Flush()
}

func comingTitle(c *comingOut) string {
	kind := map[string]string{"alarm": "Alarm", "maintenance": "Maintenance", "part": "Part at its minimum", "order": "Order finished",
		"energy": "Energy", "question": "Question"}[c.Source]
	title := c.Title
	if title == "" {
		title = c.Subject
	} else if c.Subject != "" && c.Subject != c.Title {
		title += " (" + c.Subject + ")"
	}
	return kind + ": " + title
}

func comingText(c *comingOut) string {
	s := comingAnswer(c)
	if c.Answer != nil && c.Answer.Reason == "paused" {
		s += ", if it starts again now (paused)"
	}
	return s
}

func comingAnswer(c *comingOut) string {
	if h, ok := c.Facts["late_hours"].(float64); ok && h > 0 {
		return fmt.Sprintf("%.0f h after its planned end", math.Ceil(h))
	}
	switch {
	case c.Source == "alarm":
		return fmt.Sprintf("%v %v, %v", c.Facts["type"], c.Facts["threshold"], c.Facts["likelihood"])
	case c.Answer == nil:
		return orDash(c.State)
	case c.Kind == "total":
		s := "about " + amountText(c.Answer.Q50, c.Unit)
		if l := limitText(c.Answer, c.Unit); l != "" {
			s += ", " + l
		}
		return s
	case c.State == "expected" && c.Earliest != nil && c.Latest != nil:
		return dayRange(c.Earliest, c.Latest)
	case c.State == "expected" && c.Earliest == nil:
		return "at the pace so far"
	}
	return answerText(c.Kind, c.Answer, c.Unit)
}

func runQuestionsList(_ *cobra.Command, _ []string) {
	raw, err := GetClient().RawGet(questionsPath)
	if err != nil {
		PrintError("%v", err)
	}
	if flagJSON {
		fmt.Println(prettyJSON(raw))
		return
	}
	var qs []questionOut
	if err := json.Unmarshal(raw, &qs); err != nil {
		PrintError("unexpected answer: %v", err)
	}
	if len(qs) == 0 {
		fmt.Println("No saved question. Ask one: openedge forecast ask --tag ID")
		return
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, ColorBold+"ID\tQUESTION\tANSWER\tTRUST\tNOTIFY"+ColorReset)
	for i := range qs {
		q := &qs[i]
		title, trust, notify := askedText(q), "", "—"
		if q.Name != "" {
			title = q.Name + " · " + title
		}
		if q.Answer != nil {
			trust = q.Answer.Trust
		}
		if q.Notify {
			notify = "yes"
			if q.Kind == "reach" {
				notify = fmt.Sprintf("%d days before", q.NotifyDays)
			}
		}
		_, _ = fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\n", q.ID, title, answerText(q.Kind, q.Answer, q.Unit), orDash(trust), notify)
	}
	_ = w.Flush()
}

func runQuestionsUpdate(cmd *cobra.Command, _ []string) {
	given, err := questionGiven(cmd)
	if err != nil {
		PrintError("%v", err)
	}
	if len(given) == 0 {
		PrintError("say what to change (see --help)")
	}
	c := GetClient()
	raw, note, err := saveQuestion(c.RawGet, c.RawPost, func(path string, body interface{}) ([]byte, error) {
		var out interface{}
		if perr := c.Put(path, body, &out); perr != nil {
			return nil, perr
		}
		return json.Marshal(out)
	}, fqID, given)
	if err != nil {
		PrintError("%v", err)
	}
	printQuestion(raw, note)
}

func runQuestionsDelete(_ *cobra.Command, _ []string) {
	if _, err := GetClient().RawDelete(fmt.Sprintf("%s/%d", questionsPath, fqID)); err != nil {
		PrintError("%v", err)
	}
	PrintSuccess("Question %d deleted", fqID)
}
