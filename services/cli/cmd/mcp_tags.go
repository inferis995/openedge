package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/models"
)

// ---- MCP: tags ---------------------------------------------------------------

// propIn is a property with the values and the limits it takes; limit is the
// lowest and the highest.
func propIn(kind, desc string, enum []string, limit ...float64) map[string]interface{} {
	return (&field{kind: kind, help: desc, enum: enum, limit: limit}).schema(true)
}

// propTag is a tag, named in one of the ways of tagref.go.
func propTag(desc string) map[string]interface{} {
	return map[string]interface{}{"type": []string{"integer", "string"}, "description": desc + ": its id, its name or its path"}
}

func propTagList(desc string) interface{} {
	return map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": []string{"integer", "string"}}, "description": desc}
}

func tagTools() []mcpTool {
	// filter is what selects the tags of a list.
	filter := func(p map[string]interface{}) interface{} {
		p["gateway_id"] = propInt("Only this gateway's")
		p["area_id"] = propInt("Only this area's")
		p["search"] = propStr("Text in the name, the address or the description")
		p["data_type"] = propIn("string", "Only this type", models.DataTypeNames())
		p["driver_type"] = propIn("string", "Only of gateways with this driver", models.DriverTypes())
		p["enabled"] = propBool("true: only the tags read; false: only those switched off")
		p["forced"] = propBool("true: only the tags with a forced value")
		p["historize"] = propBool("true: only the tags with a history")
		p["alarms"] = propBool("true: only the tags with alarms configured")
		p["in_alarm"] = propBool("true: only the tags in alarm now")
		p["limit"] = propIn("integer", "How many (default 100)", nil, 1, 1000)
		p["offset"] = propIn("integer", "How many to skip", nil, 0)
		return jsonSchema(p)
	}
	create := schemas(tagFields, true)
	create["gateway_id"] = propInt("The gateway that reads it")
	return []mcpTool{
		{Name: "list_tags", Description: "Tags of the organization, a page at a time: {total, tags}. For their values use get_tag_values.",
			InputSchema: filter(map[string]interface{}{
				"fields": propIn("string", "compact (default) or full, every setting", []string{"compact", "full"})})},
		{Name: "get_tag", Description: "One tag: every setting, its revision (rev) and its current value with quality and reason.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propTag("The tag"),
				"include": map[string]interface{}{"type": "array", "items": map[string]interface{}{"enum": []string{"usage", "revisions", "alarms"}},
					"description": "Also what uses it, who changed it and when, its alarms"}}, []string{"tag_id"})},
		{Name: "get_tag_values", Description: "Current values of the tags named in tag_ids or selected by the filters: {total, values}. " +
			"quality is good, uncertain or bad and why says the reason; a bad value is the last good one, never to " +
			"be given as current. source historic: from the history, the live one is not known.",
			InputSchema: filter(map[string]interface{}{"tag_ids": propTagList("These tags, by id, name or path, at most 200"),
				"not_good": propBool("Only the values that are not good")})},
		{Name: "write_tag_value", Description: "Write a value to the device and wait for it, 20 seconds at most. confirmed true: the device has " +
			"it. confirmed false with code not_confirmed: sent, it may have arrived: read the tag before writing again. An error: not " +
			"written, and message says who refused it (a rule, the tag's limits, the device).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propTag("The tag"),
				"value": map[string]interface{}{"type": []string{"number", "boolean", "string"}, "description": "In engineering units, as the tag shows it"}},
				[]string{"tag_id", "value"})},
		{Name: "force_tag_value", Description: "Put a value in place of the device's, for a sensor out of order; the device is not written. " +
			"Everybody sees it as good, with reason manual, and alarms, rules and calculations use it. lift true gives the device's value back.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propTag("The tag"),
				"value":   map[string]interface{}{"type": []string{"number", "boolean", "string"}, "description": "In engineering units"},
				"reason":  propStr("Why, for whoever sees it (required to force)"),
				"minutes": propIn("integer", "After how long the device's value comes back; 0: when lifted", nil, 0, 527040),
				"lift":    propBool("Stop forcing")}, []string{"tag_id"})},
		{Name: "create_tag", Description: "Create a tag on a gateway. For many at once use import_tags. The address (code) by protocol:\n" + driverTable(addressExamples),
			InputSchema: jsonSchemaRequired(create, []string{"gateway_id", "code", "alias", "data_type"})},
		{Name: "update_tags", Description: "Change the settings given of one or more tags, all of them or none; the others stay. What each means " +
			"is in create_tag; null takes one away. alias, code and rev only with one tag.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_ids": propTagList("The tags, by id, name or path, at most 5000"),
				"set": map[string]interface{}{"type": "object", "properties": schemas(tagFields, false), "additionalProperties": false},
				"rev": propInt("The revision the change was made on (get_tag): refused if somebody changed the tag since")},
				[]string{"tag_ids", "set"})},
		{Name: "restore_tag_revision", Description: "Give a tag back the settings of an earlier revision (get_tag with include revisions).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propTag("The tag"), "rev": propInt("The revision to go back to")},
				[]string{"tag_id", "rev"})},
		{Name: "delete_tags", Description: "Delete tags with their history. The answer lists the deleted, the ones left because something uses them " +
			"(in_use, with what: force true deletes them all the same) and the ones a legal hold keeps (held). To stop reading a tag and keep its " +
			"history set enabled false with update_tags.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_ids": propTagList("The tags, by id, name or path, at most 5000"),
				"force": propBool("Even the ones that are used")}, []string{"tag_ids"})},
		{Name: "get_tag_sheet", Description: "A gateway's tags with every setting as CSV, the format import_tags reads.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("The gateway"),
				"template": propBool("Only the headers and four examples for its protocol")}, []string{"gateway_id"})},
		{Name: "import_tags", Description: "Create and change many tags of a gateway from a CSV sheet (get_tag_sheet with template gives the headers; " +
			"Name, Address and Type are required, a column left out changes nothing). Without apply it only says what each row would do; " +
			"with apply all the rows are written, or none if one is wrong.",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"gateway_id": propInt("The gateway"), "csv": propStr("The sheet, headers included"),
				"apply": propBool("Write it (default: only check)")}, []string{"gateway_id", "csv"})},
		{Name: "set_tag_alarms", Description: "Replace a tag's alarms: send all of them, those to keep with their id (get_tag with include alarms has them).",
			InputSchema: jsonSchemaRequired(map[string]interface{}{"tag_id": propTag("The tag"),
				"alarms": map[string]interface{}{"type": "array", "items": jsonSchemaRequired(schemas(alarmFields, true), []string{"alarm_type", "severity"})}},
				[]string{"tag_id", "alarms"})},
	}
}

func tagFilterOf(args map[string]interface{}) *tagFilter {
	f := &tagFilter{gateway: intArg(args, "gateway_id"), area: intArg(args, "area_id"), search: strArg(args, "search"),
		dataType: strArg(args, "data_type"), driver: strArg(args, "driver_type"), is: map[string]bool{},
		limit: intArg(args, "limit"), offset: intArg(args, "offset")}
	if f.limit == 0 {
		f.limit = 100
	}
	for _, name := range []string{"enabled", "forced", "historize", "alarms", "in_alarm"} {
		if v, ok := args[name].(bool); ok {
			f.is[name] = v
		}
	}
	return f
}

// tagsArg is the tags an argument names, none when it is not given.
func (s *mcpServer) tagsArg(args map[string]interface{}, key string) ([]int, error) {
	return resolveTags(context.Background(), s.client, askedArgs(args).list(key))
}

// compactTag is what list_tags gives of a tag unless every setting is asked.
type compactTag struct {
	ID        int    `json:"id"`
	Alias     string `json:"alias"`
	GatewayID int    `json:"gateway_id"`
	Code      string `json:"code"`
	DataType  string `json:"data_type"`
	Unit      string `json:"eu_unit,omitempty"`
	State     string `json:"state"` // on, off or forced
}

func answer(v interface{}, err error) (string, error) {
	if err != nil {
		return "", err
	}
	return marshaled(v)
}

// marshaled writes JSON with & and < as they are: addresses and commands are
// copied out of it.
func marshaled(v interface{}) (string, error) {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "", fmt.Errorf("the answer cannot be written: %w", err)
	}
	return strings.TrimSpace(b.String()), nil
}

// tagTool runs the tools about tags. The second result is false for a tool that
// is not one of them.
func (s *mcpServer) tagTool(name string, args map[string]interface{}) (string, bool, error) {
	var out string
	var err error
	switch name {
	case "list_tags":
		out, err = s.listTags(args)
	case "get_tag_values":
		out, err = s.tagValues(args)
	case "update_tags":
		out, err = s.updateTags(args)
	case "delete_tags":
		out, err = s.deleteTags(args)
	case "get_tag_sheet", "import_tags":
		out, err = s.tagSheet(name, args)
	case "create_tag":
		body := map[string]interface{}{}
		for k, v := range args {
			if k != "org_id" {
				body[k] = v
			}
		}
		out, err = s.toolPost("/api/tags", body)
	case "get_tag", "write_tag_value", "force_tag_value", "restore_tag_revision", "set_tag_alarms":
		var ids []int
		if ids, err = s.tagsArg(args, "tag_id"); err == nil && len(ids) != 1 {
			err = errors.New("tag_id is required: one tag")
		}
		if err == nil {
			out, err = s.oneTagTool(name, ids[0], args)
		}
	default:
		return "", false, nil
	}
	return out, true, err
}

func (s *mcpServer) listTags(args map[string]interface{}) (string, error) {
	tags, total, err := listTags(s.client, tagFilterOf(args))
	if err != nil {
		return "", err
	}
	if strArg(args, "fields") == "full" {
		return answer(map[string]interface{}{"total": total, "tags": tags}, nil)
	}
	list := make([]compactTag, len(tags))
	for i := range tags {
		t := &tags[i]
		list[i] = compactTag{t.ID, t.Alias, t.GatewayID, t.Code, t.DataType, t.EuUnit, tagState(t)}
	}
	return answer(map[string]interface{}{"total": total, "tags": list}, nil)
}

// inPlantTime gives values the time of the plant, as the tools of the history
// do.
func (s *mcpServer) inPlantTime(values []tagNow) error {
	if !slices.ContainsFunc(values, func(v tagNow) bool { return v.Time != nil }) {
		return nil
	}
	loc, err := plantZone(context.Background(), s.client, "")
	if err != nil {
		return err
	}
	for i := range values {
		if at := values[i].Time; at != nil {
			*at = at.In(loc)
		}
	}
	return nil
}

func (s *mcpServer) tagValues(args map[string]interface{}) (string, error) {
	ids, err := s.tagsArg(args, "tag_ids")
	if err != nil {
		return "", err
	}
	if len(ids) > 0 {
		values, e := namedValues(s.client, ids)
		if e == nil {
			e = s.inPlantTime(values)
		}
		return answer(map[string]interface{}{"total": len(values), "values": values}, e)
	}
	values, total, err := filteredValues(s.client, tagFilterOf(args), boolArg(args, "not_good"))
	if err == nil {
		err = s.inPlantTime(values)
	}
	return answer(map[string]interface{}{"total": total, "values": values}, err)
}

func (s *mcpServer) updateTags(args map[string]interface{}) (string, error) {
	ids, err := s.tagsArg(args, "tag_ids")
	if err != nil {
		return "", err
	}
	set, _ := args["set"].(map[string]interface{})
	if len(ids) == 0 || len(set) == 0 {
		return "", errors.New("tag_ids and set are required")
	}
	raw, err := updateTags(s.client, ids, set, intArg(args, "rev"))
	return string(raw), err
}

func (s *mcpServer) deleteTags(args map[string]interface{}) (string, error) {
	ids, err := s.tagsArg(args, "tag_ids")
	if err == nil && len(ids) == 0 {
		err = errors.New("tag_ids is required")
	}
	if err != nil {
		return "", err
	}
	raw, err := deleteTags(s.client, ids, boolArg(args, "force"))
	return string(raw), err
}

func (s *mcpServer) tagSheet(name string, args map[string]interface{}) (string, error) {
	gw, err := needID(args, "gateway_id")
	if err != nil {
		return "", err
	}
	if name == "import_tags" {
		sheet := strArg(args, "csv")
		if strings.TrimSpace(sheet) == "" {
			return "", errors.New("csv is required")
		}
		raw, e := importSheet(s.client, gw, "tags.csv", []byte(sheet), boolArg(args, "apply"))
		return string(raw), e
	}
	raw, err := exportSheet(s.client, gw, "csv", boolArg(args, "template"))
	return string(raw), err
}

func (s *mcpServer) oneTagTool(name string, id int, args map[string]interface{}) (string, error) {
	path := fmt.Sprintf("/api/tags/%d", id)
	switch name {
	case "get_tag":
		return s.getTag(path, id, args)
	case "write_tag_value":
		// The plant write endpoint: the write-tags permission, the audit log,
		// and the same rules for an OAuth token as for a login. The i3X
		// endpoint wants the i3x_write flag instead, which OAuth tokens never
		// carry, so an operator allowed to write could not from the agent.
		value, ok := args["value"]
		if !ok {
			return "", errors.New("value is required")
		}
		return s.toolPost(path+"/write", map[string]interface{}{"value": value})
	case "force_tag_value":
		if boolArg(args, "lift") {
			return s.toolDelete(path + "/force")
		}
		return s.toolPut(path+"/force", pick(args, "value", "reason", "minutes"))
	case "restore_tag_revision":
		rev, err := needID(args, "rev")
		if err != nil {
			return "", err
		}
		return s.toolPost(fmt.Sprintf("%s/revisions/%d/restore", path, rev), nil)
	default: // set_tag_alarms
		alarms, ok := args["alarms"]
		if !ok {
			return "", errors.New("alarms is required")
		}
		return s.toolPut(path+"/alarms", alarms)
	}
}

func (s *mcpServer) getTag(path string, id int, args map[string]interface{}) (string, error) {
	t, err := readTag(s.client, id)
	if err != nil {
		return "", err
	}
	if t.Current != nil {
		if err = s.inPlantTime([]tagNow{*t.Current}); err != nil {
			return "", err
		}
	}
	out := struct {
		*tagWithValue
		Usage     []tagUse        `json:"usage,omitempty"`
		Revisions []tagRevision   `json:"revisions,omitempty"`
		Alarms    json.RawMessage `json:"alarms,omitempty"`
	}{tagWithValue: t}
	include, _ := args["include"].([]interface{})
	for _, what := range include {
		switch what {
		case "usage":
			err = s.client.Get(path+"/usage", &out.Usage)
		case "revisions":
			err = s.client.Get(path+"/revisions?limit=20", &out.Revisions)
			for i := range out.Revisions {
				out.Revisions[i].Tag = nil // the whole tag each time: the changes say it
			}
		case "alarms":
			err = s.client.Get(path+"/alarms", &out.Alarms)
		default:
			err = fmt.Errorf("include takes usage, revisions and alarms, not %v", what)
		}
		if err != nil {
			return "", err
		}
	}
	return answer(out, nil)
}
