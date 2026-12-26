package cmd

import (
	"encoding/json"
	"fmt"
	"strings"
)

const answerHelp = "An answer's state: expected (p50 is the likely date, between p10 and p90 8 times in 10), unlikely (probability), " +
	"not_expected (reason: stable, away = going the other way, beyond = not within look_ahead_days), recurrent (it gets there " +
	"regularly, every_days: no date to give), reached, estimated (a total with no limit, or a period over with readings missing that nobody can say is under it), learning (NOT a prediction; reason: " +
	"short_history = it takes needed_days of history in all and there are history_days; stale = the readings stopped at `at`: waiting " +
	"does not help, the device or the gateway is to be checked; no_data = nothing recorded (for a period: nothing in it, which is not zero); changed = the tag no longer fits the question). " +
	"reason paused, with any state: the order is on hold and the date holds only if it starts again now. For totals q50 is the likely " +
	"amount at period_end, between q10 and q90; current is what is measured so far (none for a period still to start; the final total when " +
	"`at` is period_end), previous the period before, partial = part of the period has no readings and the true total is higher. trust (high, medium, low) and typical_error come from trying the same calculation on the past: " +
	"always say them, and never give a low-trust date as certain"

func questionProps(extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{
		"tag_id":     propInt("The tag to ask about (either this or meter_id)"),
		"meter_id":   propInt("The energy meter to ask about (list_meters); only totals"),
		"kind":       propStr("reach = when does it get to target; total = how much in the period. Optional: worked out from the rest"),
		"target":     propNum("reach: the value to get to. total: the limit not to exceed (optional, 0 = none)"),
		"direction":  propStr("reach: up or down (default: from where the value is now)"),
		"keep_jumps": propBool("reach: count sudden jumps as usual changes. By default they are left out as refills or resets, and the answer is 'if there are no more'"),
		"period":     propStr("total: week, month (default), quarter, year, or custom with from and to"),
		"from":       propStr("total, custom period: first day, YYYY-MM-DD; it may be past or still to come"),
		"to":         propStr("total, custom period: last day included, YYYY-MM-DD, within a year from now"),
		"metric":     propStr("meters: quantity (default) or cost, from the tariffs"),
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

// forecastQuestionTools are the MCP tools of the questions weeks ahead.
func forecastQuestionTools() []mcpTool {
	return []mcpTool{
		{Name: "get_upcoming_predictions", Description: "What is coming in the organization, soonest first, from its own data and with nothing to " +
			"set up: alarm limits the forecasts see ahead, maintenance due by running hours or cycles, spare parts reaching their minimum " +
			"stock, when the production orders in progress finish (facts.late_hours: after their planned end), energy and its cost at the end " +
			"of the month, and the saved questions. attention=true is worth acting on. Use for 'what should I expect', 'what is due'. " + answerHelp,
			InputSchema: jsonSchema(map[string]interface{}{
				"source": propStr("Only these, comma separated (optional): question, alarm, maintenance, part, order, energy")})},
		{Name: "get_forecast_suggestions", Description: "What can be asked about the weeks ahead of a tag or an energy meter: can_reach, can_total, its " +
			"range, days of history, and ready-made questions (its alarm limits, empty, full, the end of the month). Use before " +
			"preview_forecast_question when the value to ask about is not known",
			InputSchema: jsonSchema(map[string]interface{}{
				"tag_id": propInt("The tag (either this or meter_id)"), "meter_id": propInt("The energy meter")})},
		{Name: "preview_forecast_question", Description: "Answer a question about the weeks or months ahead, without saving it: when a tag reaches a value " +
			"(the tank is empty, 10,000 running hours, a clogged filter) or how much a counter or meter totals in a period, and whether it " +
			"exceeds a limit. It reads the history of the quantity itself. " + answerHelp,
			InputSchema: jsonSchema(questionProps(nil))},
		{Name: "list_forecast_questions", Description: "The saved questions about the weeks ahead, each with its latest answer and its notification",
			InputSchema: jsonSchema(map[string]interface{}{})},
		{Name: "save_forecast_question", Description: "Save a question (no question_id) or change one (its author or an admin): fields not given keep " +
			"their value (note says when a limit was removed because it was in another unit). Its answer keeps itself up to date: " +
			"list_forecast_questions shows it, get_upcoming_predictions only while something is on its way. With notify, the organization's alarm " +
			"channels are told once, notify_days before the date or when the limit is going to be exceeded",
			InputSchema: jsonSchema(questionProps(map[string]interface{}{
				"question_id": propInt("The question to change; omit to save a new one"),
				"name":        propStr("Name (optional), e.g. \"Order the salt\""),
				"notify":      propBool("Notify the organization's alarm channels, once"),
				"notify_days": propInt("reach: how many days before the date (0–90, default 7)"),
			}))},
		{Name: "delete_forecast_question", Description: "Delete a saved question (its author or an admin)",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"question_id": propInt("The question")}, []string{"question_id"})},
	}
}

// questionArgs are the question's fields among a tool's arguments; numbers
// sent as text become numbers.
func questionArgs(args map[string]interface{}) (map[string]interface{}, error) {
	given := map[string]interface{}{}
	for _, k := range []string{"name", "kind", "tag_id", "meter_id", "metric", "target", "direction", "keep_jumps", "period", "from", "to",
		"notify", "notify_days"} {
		v, ok := args[k]
		if !ok {
			continue
		}
		switch k {
		case "tag_id", "meter_id", "notify_days", "target":
			if v != nil {
				n, ok := toFloat(v)
				if !ok {
					return nil, fmt.Errorf("%s must be a number", k)
				}
				v = n
			}
		case "keep_jumps", "notify":
			v = boolArg(args, k)
		}
		given[k] = v
	}
	return given, nil
}

// withoutCharts reads an answer of the API and leaves out the points of its
// chart, which an agent does not need and pays for.
func withoutCharts(raw []byte, into interface{}) (string, error) {
	if err := json.Unmarshal(raw, into); err != nil {
		return "", fmt.Errorf("unexpected answer: %w", err)
	}
	out, err := json.MarshalIndent(into, "", "  ")
	return string(out), err
}

func (s *mcpServer) forecastQuestionTool(name string, args map[string]interface{}) (string, bool, error) {
	done := func(out string, err error) (string, bool, error) { return out, true, err }
	switch name {
	case "get_upcoming_predictions":
		return done(s.upcomingPredictions(strArg(args, "source")))
	case "get_forecast_suggestions":
		tag, meter := intArg(args, "tag_id"), intArg(args, "meter_id")
		if (tag == 0) == (meter == 0) {
			return done("", fmt.Errorf("give either tag_id or meter_id"))
		}
		return done(s.toolGet(suggestionsPath(tag, meter)))
	case "list_forecast_questions":
		raw, err := s.client.RawGet(questionsPath)
		if err != nil {
			return done("", err)
		}
		return done(withoutCharts(raw, &[]questionOut{}))
	case "preview_forecast_question", "save_forecast_question":
		given, err := questionArgs(args)
		if err != nil {
			return done("", err)
		}
		var raw []byte
		var q questionOut
		if name == "preview_forecast_question" {
			raw, err = previewQuestion(s.client.RawGet, given)
		} else {
			raw, q.Note, err = saveQuestion(s.client.RawGet, s.client.RawPost, func(path string, body interface{}) ([]byte, error) {
				out, perr := s.toolPut(path, body)
				return []byte(out), perr
			}, intArg(args, "question_id"), given)
		}
		if err != nil {
			return done("", err)
		}
		return done(withoutCharts(raw, &q))
	case "delete_forecast_question":
		id := intArg(args, "question_id")
		if id == 0 {
			return done("", fmt.Errorf("question_id is required"))
		}
		if _, err := s.toolDelete(fmt.Sprintf("%s/%d", questionsPath, id)); err != nil {
			return done("", err)
		}
		return done(fmt.Sprintf("question %d deleted", id), nil)
	}
	return "", false, nil
}

// upcomingPredictions reads what is coming, only of the sources given.
func (s *mcpServer) upcomingPredictions(sources string) (string, error) {
	raw, err := s.client.RawGet("/api/forecast/upcoming")
	if err != nil {
		return "", err
	}
	var up struct {
		Items []comingOut `json:"items"`
	}
	if err = json.Unmarshal(raw, &up); err != nil {
		return "", fmt.Errorf("unexpected answer: %w", err)
	}
	if sources != "" {
		want := map[string]bool{}
		for _, x := range strings.Split(sources, ",") {
			want[strings.TrimSpace(x)] = true
		}
		kept := []comingOut{}
		for i := range up.Items {
			if want[up.Items[i].Source] {
				kept = append(kept, up.Items[i])
			}
		}
		up.Items = kept
	}
	out, err := json.MarshalIndent(up, "", "  ")
	return string(out), err
}
