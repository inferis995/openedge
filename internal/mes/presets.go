package mes

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// Preset is a starting point for a connector to a well-known ERP: data
// only, no code of its own. A REST (or CSV) connector made from it gets its
// URLs, paging, authentication, field mapping and confirmation endpoint, the
// {placeholders} filled from the parameters given; the user edits the
// result as any connector (docs/modules/MES.md "Preset"). Presets are
// tested against mocks only: every name is to be checked on the customer's
// system.
type Preset struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"`
	// Params are the placeholders the preset's values carry ({host}).
	Params []string `json:"params"`
	// Secrets says what the connector's secret and second secret are.
	Secret  string          `json:"secret"`
	Secret2 string          `json:"secret2,omitempty"`
	Config  ConnectorConfig `json:"config"`
	Mapping erp.Mapping     `json:"mapping"`
}

const fusionAPI = "https://{host}/fscmRestApi/resources/11.13.18.05/"

// presets are the presets, by id.
var presets = map[string]Preset{
	"oracle_fusion": {
		ID: "oracle_fusion", Label: "Oracle Fusion Cloud SCM (Manufacturing)", Kind: "rest", Params: []string{"host", "organization"},
		Secret: "the integration user's password (basic) or the client secret (oauth2, Oracle IAM)",
		Config: ConnectorConfig{
			PullURL:   fusionAPI + "workOrders?onlyData=true&expand=WorkOrderOperation&q=OrganizationCode='{organization}'",
			ItemsPath: "items", Auth: "basic",
			Paging:            &Paging{Mode: "offset", OffsetParam: "offset", LimitParam: "limit", HasMorePath: "hasMore", Limit: 100},
			ConfirmOperations: true,
			OperationPushURL:  fusionAPI + "operationTransactions",
			ConfirmationExtra: map[string]interface{}{"OrganizationCode": "{organization}", "SourceSystemCode": "OPENEDGE",
				"SourceSystemType": "EXTERNAL", "TransactionType": "COMPLETE"},
			ConfirmationIDPath: "TransactionHeaderId",
			Headers:            map[string]string{"REST-Framework-Version": "4"},
		},
		Mapping: erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "WorkOrderNumber", erp.FieldExternalRef: "WorkOrderId", erp.FieldItem: "ItemNumber",
				erp.FieldItemDescription: "WorkOrderDescription", erp.FieldQuantity: "PlannedStartQuantity", erp.FieldUOM: "UOMCode",
				erp.FieldPlannedStart: "PlannedStartDate", erp.FieldPlannedEnd: "PlannedCompletionDate", erp.FieldOperations: "WorkOrderOperation"},
			Operations: map[string]string{erp.OpNumber: "OperationSequenceNumber", erp.OpName: "OperationName", erp.OpWorkCenter: "WorkCenterCode"},
			OperationConfirmations: map[string]string{erp.OpConfCode: "WorkOrderNumber", erp.OpConfOperation: "OperationSequenceNumber",
				erp.OpConfGood: "TransactionQuantity", erp.OpConfUOM: "TransactionUnitOfMeasure", erp.OpConfCompletedAt: "TransactionDate"},
		},
	},
	"netsuite": {
		ID: "netsuite", Label: "Oracle NetSuite (REST, SuiteQL)", Kind: "rest", Params: []string{"account", "client_id", "certificate_id"},
		Secret: "the private key (PEM) of the certificate uploaded for the machine-to-machine integration",
		Config: ConnectorConfig{
			PullURL:    "https://{account}.suitetalk.api.netsuite.com/services/rest/query/v1/suiteql?limit=500",
			PullMethod: "POST",
			PullBody: `{"q": "SELECT id, tranid, BUILTIN.DF(assemblyitem) AS item, quantity, startdate, enddate FROM transaction ` +
				`WHERE type = 'WorkOrd' AND status IN ('WorkOrd:B', 'WorkOrd:D')"}`,
			Headers:   map[string]string{"Prefer": "transient"},
			ItemsPath: "items", Auth: "oauth2",
			OAuth2: &OAuth2Config{TokenURL: "https://{account}.suitetalk.api.netsuite.com/services/rest/auth/oauth2/v1/token",
				ClientID: "{client_id}", Scope: "rest_webservices", ClientAuth: "private_key_jwt", Algorithm: "PS256", KeyID: "{certificate_id}",
				JWTScopeClaim: true},
			Paging:             &Paging{Mode: "next_link", NextPath: "links[rel=next].href"},
			PushURL:            "https://{account}.suitetalk.api.netsuite.com/services/rest/record/v1/workOrder/{external_ref}/!transform/workOrderCompletion",
			MappedOnly:         true,
			ConfirmationIDPath: "header:Location",
			DateLayout:         "1/2/2006",
		},
		Mapping: erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "tranid", erp.FieldExternalRef: "id", erp.FieldItem: "item", erp.FieldQuantity: "quantity",
				erp.FieldPlannedStart: "startdate", erp.FieldPlannedEnd: "enddate"},
			Confirmations: map[string]string{erp.ConfGood: "completedQuantity"},
		},
	},
	"infor_m3": {
		ID: "infor_m3", Label: "Infor CloudSuite / M3 (ION API)", Kind: "rest",
		Params: []string{"ion_url", "token_url", "client_id", "service_account", "facility"},
		Secret: "the client secret (cs of the .ionapi file)", Secret2: "the service account's secret key (sask)",
		Config: ConnectorConfig{
			PullURL:   "{ion_url}/M3/m3api-rest/v2/execute/PMS100MI/Select?FACI={facility}&maxrecs=0",
			ItemsPath: "results.0.records", Auth: "oauth2",
			OAuth2: &OAuth2Config{TokenURL: "{token_url}", ClientID: "{client_id}", Grant: "password", Username: "{service_account}",
				ClientAuth: "body"},
			DateLayout:            "20060102",
			PushURL:               "{ion_url}/M3/m3api-rest/v2/execute/PMS050MI/RptReceipt",
			OperationPushURL:      "{ion_url}/M3/m3api-rest/v2/execute/PMS070MI/RptOperation",
			ConfirmOperations:     true,
			PushEncoding:          "query",
			MappedOnly:            true,
			ConfirmationExtra:     map[string]interface{}{"FACI": "{facility}"},
			ConfirmationErrorPath: "results.0.errorMessage",
		},
		Mapping: erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "MFNO", erp.FieldExternalRef: "MFNO", erp.FieldItem: "PRNO", erp.FieldQuantity: "ORQA",
				erp.FieldUOM: "MAUN", erp.FieldPlannedStart: "STDT", erp.FieldPlannedEnd: "FIDT"},
			Confirmations: map[string]string{erp.ConfCode: "MFNO", erp.ConfGood: "RPQA"},
			OperationConfirmations: map[string]string{erp.OpConfCode: "MFNO", erp.OpConfOperation: "OPNO", erp.OpConfGood: "MAQA",
				erp.OpConfScrap: "SCQA"},
		},
	},
	"epicor_kinetic": {
		ID: "epicor_kinetic", Label: "Epicor Kinetic (REST v2, OData v4)", Kind: "rest", Params: []string{"base_url", "company"},
		Secret: "the integration user's password (basic)", Secret2: "the API key (x-api-key)",
		Config: ConnectorConfig{
			PullURL: "{base_url}/api/v2/odata/{company}/Erp.BO.JobEntrySvc/JobEntries?$filter=JobReleased%20eq%20true%20and%20JobComplete%20eq%20false" +
				"&$expand=JobOpers",
			ItemsPath: "value", Auth: "basic", APIKeyHeader: "x-api-key",
			Paging:            &Paging{Mode: "next_link", NextPath: "@odata.nextLink"},
			PushURL:           "{base_url}/api/v2/efx/{company}/OpenEdge/ReportQuantity",
			OperationPushURL:  "{base_url}/api/v2/efx/{company}/OpenEdge/ReportQuantity",
			ConfirmOperations: true,
			MappedOnly:        true,
		},
		Mapping: erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "JobNum", erp.FieldExternalRef: "JobNum", erp.FieldItem: "PartNum",
				erp.FieldItemDescription: "PartDescription", erp.FieldQuantity: "ProdQty", erp.FieldUOM: "IUM",
				erp.FieldPlannedStart: "StartDate", erp.FieldPlannedEnd: "ReqDueDate", erp.FieldOperations: "JobOpers"},
			Operations:    map[string]string{erp.OpNumber: "OprSeq", erp.OpName: "OpDesc", erp.OpWorkCenter: "OpCode"},
			Confirmations: map[string]string{erp.ConfCode: "JobNum", erp.ConfGood: "Quantity", erp.ConfScrap: "ScrapQuantity"},
			OperationConfirmations: map[string]string{erp.OpConfCode: "JobNum", erp.OpConfOperation: "OprSeq", erp.OpConfGood: "Quantity",
				erp.OpConfScrap: "ScrapQuantity"},
		},
	},
	"sage_x3": {
		ID: "sage_x3", Label: "Sage X3 (CSV, import/export templates)", Kind: "csv",
		Secret: "none: the files are exchanged through the connector's directory",
		Config: ConnectorConfig{Delimiter: ";", DateLayout: "20060102"},
		Mapping: erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "MFGNUM", erp.FieldExternalRef: "MFGNUM", erp.FieldItem: "ITMREF",
				erp.FieldItemDescription: "ITMDES1", erp.FieldQuantity: "EXTQTY", erp.FieldUOM: "UOM", erp.FieldPlannedStart: "STRDAT",
				erp.FieldPlannedEnd: "ENDDAT"},
			Confirmations: map[string]string{erp.ConfCode: "MFGNUM", erp.ConfItem: "ITMREF", erp.ConfGood: "CPLQTY", erp.ConfScrap: "REJQTY",
				erp.ConfUOM: "UOM", erp.ConfCompletedAt: "IPTDAT"},
		},
	},
}

// Presets lists the presets, by id.
func Presets() []Preset {
	out := make([]Preset, 0, len(presets))
	for id := range presets {
		out = append(out, presets[id])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ApplyPreset fills what a connector leaves empty from a preset, its
// {placeholders} filled from params: a value the connector carries wins
// (a whole oauth2 or paging object, a field of the mapping).
func ApplyPreset(c *Connector, id string, params map[string]string) error {
	p, ok := presets[id]
	if !ok {
		names := make([]string, 0, len(presets))
		for k := range presets {
			names = append(names, k)
		}
		sort.Strings(names)
		return invalid("preset: one of %s", strings.Join(names, ", "))
	}
	if c.Kind == "" {
		c.Kind = p.Kind
	}
	if c.Kind != p.Kind {
		return invalid("preset %s is a %s connector", id, p.Kind)
	}
	pairs := make([]string, 0, 2*len(p.Params))
	for _, k := range p.Params {
		v := strings.TrimSpace(params[k])
		if v == "" {
			return invalid("preset %s: preset_params.%s is needed (%s)", id, k, strings.Join(p.Params, ", "))
		}
		bad := " \t\r\n\"'{}?#&"
		if k == "service_account" || k == "client_id" {
			bad = " \t\r\n\"'{}" // not in a URL: ION's saak is TENANT#…
		}
		if strings.ContainsAny(v, bad) || len(v) > 300 {
			return invalid("preset_params.%s: no spaces, quotes, braces (nor ? # & in a URL)", k)
		}
		if k != "base_url" && k != "ion_url" && k != "token_url" && strings.Contains(v, "/") {
			return invalid("preset_params.%s: no slash", k)
		}
		pairs = append(pairs, "{"+k+"}", strings.TrimRight(v, "/"))
	}
	fill := strings.NewReplacer(pairs...)
	// The preset's config as JSON, the placeholders filled, the
	// connector's own values over it.
	raw, _ := json.Marshal(p.Config)
	var filled string
	{
		var v interface{}
		_ = json.Unmarshal(raw, &v)
		v = fillAll(v, fill)
		b, _ := json.Marshal(v)
		filled = string(b)
	}
	var base map[string]interface{}
	_ = json.Unmarshal([]byte(filled), &base)
	own, _ := json.Marshal(c.Config)
	var mine map[string]interface{}
	_ = json.Unmarshal(own, &mine)
	for k, v := range mine {
		base[k] = v
	}
	merged, _ := json.Marshal(base)
	var cfg ConnectorConfig
	if err := json.Unmarshal(merged, &cfg); err != nil {
		return invalid("preset %s: %v", id, err)
	}
	cfg.Preset = id
	c.Config = cfg
	mergeMapping(&c.Mapping.Orders, p.Mapping.Orders)
	mergeMapping(&c.Mapping.Confirmations, p.Mapping.Confirmations)
	if len(p.Mapping.Operations) > 0 {
		mergeMapping(&c.Mapping.Operations, p.Mapping.Operations)
	}
	if len(p.Mapping.OperationConfirmations) > 0 {
		mergeMapping(&c.Mapping.OperationConfirmations, p.Mapping.OperationConfirmations)
	}
	return nil
}

// fillAll fills the placeholders in every string of a decoded JSON value.
func fillAll(v interface{}, r *strings.Replacer) interface{} {
	switch x := v.(type) {
	case string:
		return r.Replace(x)
	case map[string]interface{}:
		for k, e := range x {
			x[k] = fillAll(e, r)
		}
	case []interface{}:
		for i, e := range x {
			x[i] = fillAll(e, r)
		}
	}
	return v
}
