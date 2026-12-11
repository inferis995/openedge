package mes

import (
	"net/url"
	"strings"

	"github.com/ralph/industrial-edge-middleware/internal/mes/erp"
)

// DynamicsConfig is how a Microsoft Dynamics 365 connector (kind
// "dynamics") reaches its ERP (docs/modules/MES.md "Microsoft Dynamics
// 365"). Two variants, both OData v4 behind Microsoft Entra ID (OAuth2
// client credentials, the secret is the app registration's client secret):
//   - business_central: {base_url}/{api_path}/companies({company_id})/{entity};
//     base_url https://api.businesscentral.dynamics.com/v2.0/{tenant}/{environment}.
//     The orders default to the analytics API's manufacturingProductionOrders
//     (api/microsoft/analytics/v1.0); confirmations go to an entity of a
//     custom API page (confirmation_api_path, confirmation_entity), as the
//     standard API has none for production output.
//   - finance_operations: {base_url}/data/{entity} (ProductionOrderHeaders),
//     cross-company and a dataAreaId filter optional; confirmations to a
//     data entity the customer names (a journal of reports as finished or of
//     route cards), with dataAreaId added.
//
// It runs on the REST connector's machinery (restView): paging by
// @odata.nextLink, the token cached until it expires, confirmations claimed,
// sent once and kept with the id the ERP gave them.
type DynamicsConfig struct {
	Variant     string `json:"variant,omitempty"`
	TenantID    string `json:"tenant_id,omitempty"`
	ClientID    string `json:"client_id,omitempty"`
	Environment string `json:"environment,omitempty"`
	CompanyID   string `json:"company_id,omitempty"`
	// BaseURL: Business Central's is derived from the tenant and the
	// environment; Finance and Operations' is the environment's
	// (https://contoso.operations.dynamics.com).
	BaseURL string `json:"base_url,omitempty"`
	// APIPath (Business Central): api/microsoft/analytics/v1.0 by default;
	// api/v2.0, or a custom API page's api/{publisher}/{group}/{version}.
	APIPath      string `json:"api_path,omitempty"`
	OrdersEntity string `json:"orders_entity,omitempty"`
	// OrdersQuery: query options as they go in the URL
	// ($filter=status eq 'Released').
	OrdersQuery string `json:"orders_query,omitempty"`
	// CrossCompany and DataAreaID (Finance and Operations): read every
	// legal entity's orders, or filter one (and write it on confirmations).
	CrossCompany bool   `json:"cross_company,omitempty"`
	DataAreaID   string `json:"data_area_id,omitempty"`
	// ConfirmationAPIPath (Business Central, api_path by default) and
	// ConfirmationEntity: where confirmations are POSTed; none without an
	// entity.
	ConfirmationAPIPath string `json:"confirmation_api_path,omitempty"`
	ConfirmationEntity  string `json:"confirmation_entity,omitempty"`
	// OperationConfirmationEntity: where the operations' confirmations go
	// (confirm_operations), ConfirmationEntity by default.
	OperationConfirmationEntity string `json:"operation_confirmation_entity,omitempty"`
	// ConfirmationIDFields name the answer's fields that identify a
	// confirmation (id; F&O: the journal and line numbers).
	ConfirmationIDFields []string `json:"confirmation_id_fields,omitempty"`
	// TokenURL and Scope default to Entra ID's for the tenant and the
	// service; set only for a sovereign cloud or a test.
	TokenURL string `json:"token_url,omitempty"`
	Scope    string `json:"scope,omitempty"`
	MaxPages int    `json:"max_pages,omitempty"`
}

// The variants.
const (
	DynamicsBC = "business_central"
	DynamicsFO = "finance_operations"
)

// DynamicsDefaultMapping is the mapping a Dynamics connector starts from; a
// field given wins. Business Central: the analytics API's
// manufacturingProductionOrder; Finance and Operations: the
// ProductionOrderHeaders entity (ProdProductionOrderHeaderEntity). The
// confirmation fields are examples for a custom entity, to be matched to it.
func DynamicsDefaultMapping(variant string) erp.Mapping {
	if variant == DynamicsFO {
		return erp.Mapping{
			Orders: map[string]string{erp.FieldCode: "ProductionOrderNumber", erp.FieldExternalRef: "ProductionOrderNumber",
				erp.FieldItem: "ItemNumber", erp.FieldQuantity: "ScheduledQuantity", erp.FieldPlannedStart: "ScheduledStartDate",
				erp.FieldPlannedEnd: "ScheduledEndDate"},
			Confirmations: map[string]string{erp.ConfCode: "ProductionOrderNumber", erp.ConfGood: "ReportedGoodQuantity",
				erp.ConfScrap: "ReportedErrorQuantity", erp.ConfCompletedAt: "ReportedAsFinishedDate"},
			OperationConfirmations: map[string]string{erp.OpConfCode: "ProductionOrderNumber", erp.OpConfOperation: "OperationNumber",
				erp.OpConfGood: "ReportedGoodQuantity", erp.OpConfScrap: "ReportedErrorQuantity"},
		}
	}
	return erp.Mapping{
		Orders: map[string]string{erp.FieldCode: "no", erp.FieldExternalRef: "no", erp.FieldItem: "sourceNo",
			erp.FieldItemDescription: "description", erp.FieldQuantity: "quantity", erp.FieldPlannedStart: "startingDate",
			erp.FieldPlannedEnd: "endingDate"},
		Confirmations: map[string]string{erp.ConfCode: "orderNo", erp.ConfGood: "outputQuantity", erp.ConfScrap: "scrapQuantity",
			erp.ConfCompletedAt: "postingDate"},
		OperationConfirmations: map[string]string{erp.OpConfCode: "orderNo", erp.OpConfOperation: "operationNo",
			erp.OpConfGood: "outputQuantity", erp.OpConfScrap: "scrapQuantity"},
	}
}

func odataName(s string) bool {
	return len(s) <= 120 && !strings.ContainsAny(s, "/?#& '\"\r\n")
}

// checkDynamics fills a Dynamics connector's defaults and checks every URL
// it derives against the outbound policy.
//
//nolint:gocyclo // one default or one check per setting
func checkDynamics(c *Connector) error {
	if c.Config.Dynamics == nil {
		c.Config.Dynamics = &DynamicsConfig{}
	}
	d := c.Config.Dynamics
	if d.Variant == "" {
		d.Variant = DynamicsBC
	}
	if d.Variant != DynamicsBC && d.Variant != DynamicsFO {
		return invalid("dynamics.variant: business_central or finance_operations")
	}
	for _, f := range []struct{ v, w string }{{d.TenantID, "tenant_id"}, {d.Environment, "environment"}, {d.CompanyID, "company_id"},
		{d.DataAreaID, "data_area_id"}, {d.ClientID, "client_id"}} {
		if len(f.v) > 200 || strings.ContainsAny(f.v, "/?#&'\" \r\n()") {
			return invalid("dynamics.%s: no spaces, slashes, quotes or parentheses", f.w)
		}
	}
	for _, f := range []string{d.OrdersEntity, d.ConfirmationEntity, d.OperationConfirmationEntity} {
		if !odataName(f) {
			return invalid("dynamics: an entity is a name")
		}
	}
	for _, f := range []string{d.APIPath, d.ConfirmationAPIPath} {
		if len(f) > 200 || strings.ContainsAny(f, "?#& \r\n") || strings.Contains(f, "..") {
			return invalid("dynamics.api_path: a path such as api/v2.0")
		}
	}
	if len(d.OrdersQuery) > 2000 || strings.ContainsAny(d.OrdersQuery, "#\r\n") {
		return invalid("dynamics.orders_query: query options up to 2000 characters")
	}
	if d.MaxPages <= 0 || d.MaxPages > 1000 {
		d.MaxPages = 50
	}
	if d.TenantID == "" && d.TokenURL == "" {
		return invalid("dynamics.tenant_id: the Microsoft Entra tenant (its id or domain)")
	}
	if d.ClientID == "" {
		return invalid("dynamics.client_id: the app registration's application id (the secret is its client secret)")
	}
	if d.TokenURL == "" {
		d.TokenURL = "https://login.microsoftonline.com/" + d.TenantID + "/oauth2/v2.0/token"
	}
	if d.Variant == DynamicsBC {
		if d.BaseURL == "" {
			if d.Environment == "" {
				d.Environment = "production"
			}
			d.BaseURL = "https://api.businesscentral.dynamics.com/v2.0/" + d.TenantID + "/" + d.Environment
		}
		if d.CompanyID == "" {
			return invalid("dynamics.company_id: the company's id (GET …/api/v2.0/companies)")
		}
		if d.APIPath == "" {
			d.APIPath = "api/microsoft/analytics/v1.0"
		}
		if d.OrdersEntity == "" {
			d.OrdersEntity = "manufacturingProductionOrders"
		}
		if d.Scope == "" {
			d.Scope = "https://api.businesscentral.dynamics.com/.default"
		}
		if len(d.ConfirmationIDFields) == 0 {
			d.ConfirmationIDFields = []string{"id"}
		}
	} else {
		if d.BaseURL == "" {
			return invalid("dynamics.base_url: the environment's URL (https://contoso.operations.dynamics.com)")
		}
		if d.OrdersEntity == "" {
			d.OrdersEntity = "ProductionOrderHeaders"
		}
		if d.Scope == "" {
			d.Scope = strings.TrimRight(d.BaseURL, "/") + "/.default"
		}
	}
	d.BaseURL = strings.TrimRight(d.BaseURL, "/")
	if err := checkURL(d.BaseURL, "dynamics.base_url"); err != nil {
		return err
	}
	o := &OAuth2Config{TokenURL: d.TokenURL, ClientID: d.ClientID, Scope: d.Scope}
	if err := o.check("dynamics"); err != nil {
		return err
	}
	for _, f := range d.ConfirmationIDFields {
		if !odataName(f) {
			return invalid("dynamics.confirmation_id_fields: field names")
		}
	}
	def := DynamicsDefaultMapping(d.Variant)
	mergeMapping(&c.Mapping.Orders, def.Orders)
	mergeMapping(&c.Mapping.Confirmations, def.Confirmations)
	mergeMapping(&c.Mapping.OperationConfirmations, def.OperationConfirmations)
	return nil
}

// entityURL is an entity set's URL.
func (d *DynamicsConfig) entityURL(apiPath, entity string) string {
	if d.Variant == DynamicsFO {
		return d.BaseURL + "/data/" + entity
	}
	return d.BaseURL + "/" + strings.Trim(apiPath, "/") + "/companies(" + d.CompanyID + ")/" + entity
}

// restView is the connector as a REST connector: the URLs, the OData v4
// paging, Entra ID's client credentials, only the mapped fields in a
// confirmation (an OData entity refuses the others).
func (d *DynamicsConfig) restView(c *Connector) (*Connector, error) {
	rc := *c
	cf := c.Config
	cf.Dynamics, cf.SAP, cf.Odoo = nil, nil, nil
	cf.Auth = "oauth2"
	cf.OAuth2 = &OAuth2Config{TokenURL: d.TokenURL, ClientID: d.ClientID, Scope: d.Scope, Grant: "client_credentials", ClientAuth: "basic"}
	cf.ItemsPath = "value"
	cf.Paging = &Paging{Mode: "next_link", NextPath: "@odata.nextLink", MaxPages: d.MaxPages, Limit: 100}
	cf.PullMethod, cf.PullBody, cf.PushEncoding = "", "", "json"
	cf.MappedOnly = true
	cf.ConfirmationIDPath = strings.Join(d.ConfirmationIDFields, ",")
	cf.ConfirmationExtra = map[string]interface{}{}
	for k, v := range c.Config.ConfirmationExtra {
		cf.ConfirmationExtra[k] = v
	}
	pull := d.entityURL(d.APIPath, d.OrdersEntity)
	q := url.Values{}
	if d.Variant == DynamicsFO {
		if d.CrossCompany {
			q.Set("cross-company", "true")
		}
		if d.DataAreaID != "" {
			if _, ok := cf.ConfirmationExtra["dataAreaId"]; !ok {
				cf.ConfirmationExtra["dataAreaId"] = d.DataAreaID
			}
		}
	}
	query := q.Encode()
	filter := ""
	if d.Variant == DynamicsFO && d.DataAreaID != "" {
		filter = "dataAreaId eq '" + d.DataAreaID + "'"
	}
	opts := d.OrdersQuery
	if filter != "" {
		if strings.Contains(opts, "$filter=") {
			opts = strings.Replace(opts, "$filter=", "$filter="+url.QueryEscape(filter)+" and ", 1)
		} else {
			if opts != "" {
				opts += "&"
			}
			opts += "$filter=" + url.QueryEscape(filter)
		}
	}
	for _, part := range []string{query, strings.TrimPrefix(opts, "?")} {
		if part == "" {
			continue
		}
		if strings.Contains(pull, "?") {
			pull += "&" + part
		} else {
			pull += "?" + part
		}
	}
	cf.PullURL = strings.ReplaceAll(pull, " ", "%20")
	cf.PushURL, cf.OperationPushURL = "", ""
	if d.ConfirmationEntity != "" {
		api := d.ConfirmationAPIPath
		if api == "" {
			api = d.APIPath
		}
		cf.PushURL = d.entityURL(api, d.ConfirmationEntity)
		if d.OperationConfirmationEntity != "" {
			cf.OperationPushURL = d.entityURL(api, d.OperationConfirmationEntity)
		}
	}
	for _, u := range []struct{ v, w string }{{cf.PullURL, "orders"}, {cf.PushURL, "confirmations"}, {cf.OperationPushURL, "operation confirmations"}} {
		if err := checkURL(u.v, "dynamics "+u.w); err != nil {
			return nil, err
		}
	}
	rc.Config = cf
	return &rc, nil
}
