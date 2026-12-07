package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Offline fixture for the billing budgets endpoints. It mirrors the wire shapes
// internal/client/budgets.go expects: a bare object on GET, {"budget":{...}} on
// POST and PATCH, {"id":"..."} on DELETE. Only the acme collection is served, so
// a configuration aimed at another enterprise fails instead of passing, and any
// method or body outside the client's contract is recorded as a problem.
const (
	budgetAddr   = "github_enterprise_budget.test"
	budgetPrefix = "/enterprises/acme/settings/billing/budgets"
	// GitHub answers with the organization's display name, never with the
	// login the configuration sent.
	budgetVisibleEntityName = "Acme Corporation"
	// Read-only amount reported on every response.
	budgetConsumed = 12.5
)

// fakeBudget is one remote budget. entityName keeps the login that was sent;
// response() substitutes the display name for an organization budget.
type fakeBudget struct {
	id                  string
	scope               string
	entityName          string
	user                string
	amount              int64
	preventFurtherUsage bool
	typ                 string
	sku                 string
	willAlert           bool
	alertRecipients     []string
	expiresAt           string
}

func entityOf(b *fakeBudget) string {
	if b.scope == "organization" {
		return budgetVisibleEntityName
	}
	return b.entityName
}

func (b *fakeBudget) response() map[string]any {
	out := map[string]any{
		"id":                    b.id,
		"budget_scope":          b.scope,
		"budget_entity_name":    entityOf(b),
		"budget_amount":         b.amount,
		"prevent_further_usage": b.preventFurtherUsage,
		"budget_type":           b.typ,
		"budget_product_sku":    b.sku,
		"budget_alerting": map[string]any{
			"will_alert":       b.willAlert,
			"alert_recipients": b.alertRecipients,
		},
		"consumed_amount": budgetConsumed,
	}
	if b.user != "" {
		out["user"] = b.user
	}
	if b.expiresAt != "" {
		out["expires_at"] = b.expiresAt
	}
	return out
}

// budgetPatch keeps one PATCH body so a test can assert the exact mutable keys.
type budgetPatch struct {
	id   string
	body map[string]any
}

// budgetRead records what the latest item GET answered: the path shows the
// identity the read composed, entityName the visible name it returned.
type budgetRead struct {
	method, path string
	id           string
	entityName   string
}

type budgetAPI struct {
	mu       sync.Mutex
	budgets  map[string]*fakeBudget
	created  []string // budget IDs in creation order
	deletes  []string // every DELETE attempt, in order
	patches  []budgetPatch
	requests []string // method, path and body of every request
	problems []string // unexpected method or body, with a clear message
	lastRead budgetRead
	nextID   int
}

func newBudgetAPI(t *testing.T) (*budgetAPI, string) {
	t.Helper()
	a := &budgetAPI{budgets: map[string]*fakeBudget{}}
	s := httptest.NewServer(http.HandlerFunc(a.serve))
	t.Cleanup(s.Close)
	return a, s.URL
}

func (a *budgetAPI) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	reply := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	if r.Header.Get("Authorization") != "Bearer mock-token" {
		reply(http.StatusUnauthorized, map[string]string{"message": "unauthorized"})
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		a.unexpected(fmt.Sprintf("%s %s: reading the body: %v", r.Method, r.URL.Path, err))
		reply(http.StatusBadRequest, map[string]string{"message": "unreadable body"})
		return
	}
	a.requests = append(a.requests, fmt.Sprintf("%s %s body=%s", r.Method, r.URL.Path, logBody(raw)))

	rest, ok := strings.CutPrefix(r.URL.Path, budgetPrefix)
	if !ok {
		a.unexpected(fmt.Sprintf("%s %s: outside %s", r.Method, r.URL.Path, budgetPrefix))
		reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	id := ""
	switch {
	case rest == "":
	case strings.HasPrefix(rest, "/") && len(rest) > 1 && !strings.Contains(rest[1:], "/"):
		id = rest[1:]
	default:
		a.unexpected(fmt.Sprintf("%s %s: malformed budget path", r.Method, r.URL.Path))
		reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}

	switch {
	case id == "" && r.Method == http.MethodGet:
		list := []map[string]any{}
		for _, created := range a.created {
			if b, ok := a.budgets[created]; ok {
				list = append(list, b.response())
			}
		}
		reply(http.StatusOK, map[string]any{"budgets": list, "has_next_page": false})
	case id == "" && r.Method == http.MethodPost:
		a.create(w, reply, raw)
	case id != "" && r.Method == http.MethodGet:
		b, ok := a.budgets[id]
		if !ok {
			reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
			return
		}
		a.lastRead = budgetRead{method: r.Method, path: r.URL.Path, id: b.id, entityName: entityOf(b)}
		reply(http.StatusOK, b.response())
	case id != "" && r.Method == http.MethodPatch:
		a.update(w, reply, id, raw)
	case id != "" && r.Method == http.MethodDelete:
		a.remove(w, reply, id, raw)
	default:
		a.unexpected(fmt.Sprintf("%s %s: method is not served for budgets", r.Method, r.URL.Path))
		reply(http.StatusMethodNotAllowed, map[string]string{"message": "method not allowed"})
	}
}

func (a *budgetAPI) create(w http.ResponseWriter, reply func(int, any), raw []byte) {
	body, ok := a.decode("POST", raw, map[string]bool{
		"budget_amount": true, "prevent_further_usage": true, "budget_scope": true,
		"budget_type": true, "budget_alerting": true, "budget_entity_name": true,
		"user": true, "budget_product_sku": true, "expires_at": true,
	})
	if !ok {
		reply(http.StatusUnprocessableEntity, map[string]string{"message": "unexpected create body"})
		return
	}
	for _, required := range []string{"budget_amount", "prevent_further_usage", "budget_scope", "budget_type", "budget_alerting"} {
		if _, present := body[required]; !present {
			a.unexpected("POST: body is missing " + required)
			reply(http.StatusUnprocessableEntity, map[string]string{"message": "missing " + required})
			return
		}
	}
	amount, whole := wholeNumber(body["budget_amount"])
	if !whole {
		a.unexpected(fmt.Sprintf("POST: budget_amount = %v, want a whole number", body["budget_amount"]))
		reply(http.StatusUnprocessableEntity, map[string]string{"message": "budget_amount must be a whole number"})
		return
	}
	prevent, ok := body["prevent_further_usage"].(bool)
	scope, scopeOK := body["budget_scope"].(string)
	typ, typeOK := body["budget_type"].(string)
	will, recipients, alertingOK := a.alerting("POST", body)
	if !ok || !scopeOK || scope == "" || !typeOK || typ == "" || !alertingOK {
		if !ok {
			a.unexpected("POST: prevent_further_usage is missing or not a boolean")
		}
		if !scopeOK || scope == "" {
			a.unexpected("POST: budget_scope is missing or not a string")
		}
		if !typeOK || typ == "" {
			a.unexpected("POST: budget_type is missing or not a string")
		}
		reply(http.StatusUnprocessableEntity, map[string]string{"message": "unexpected create body"})
		return
	}
	entity, _ := body["budget_entity_name"].(string)
	user, _ := body["user"].(string)
	sku, _ := body["budget_product_sku"].(string)
	expires, _ := body["expires_at"].(string)

	a.nextID++
	id := strconv.Itoa(a.nextID)
	b := &fakeBudget{
		id: id, scope: scope, entityName: entity, user: user, amount: amount,
		preventFurtherUsage: prevent, typ: typ, sku: sku, willAlert: will,
		alertRecipients: recipients, expiresAt: expires,
	}
	a.budgets[id] = b
	a.created = append(a.created, id)
	reply(http.StatusCreated, map[string]any{"budget": b.response()})
}

// update accepts only the three mutable keys the client sends, so an extra
// field in a PATCH becomes a recorded failure instead of a silent write.
func (a *budgetAPI) update(w http.ResponseWriter, reply func(int, any), id string, raw []byte) {
	b, ok := a.budgets[id]
	if !ok {
		reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	body, ok := a.decode("PATCH "+id, raw, map[string]bool{
		"budget_amount": true, "prevent_further_usage": true, "budget_alerting": true,
	})
	if !ok {
		reply(http.StatusUnprocessableEntity, map[string]string{"message": "unexpected update body"})
		return
	}
	for _, required := range []string{"budget_amount", "prevent_further_usage", "budget_alerting"} {
		if _, present := body[required]; !present {
			a.unexpected("PATCH " + id + ": body is missing " + required)
			reply(http.StatusUnprocessableEntity, map[string]string{"message": "missing " + required})
			return
		}
	}
	amount, whole := wholeNumber(body["budget_amount"])
	prevent, preventOK := body["prevent_further_usage"].(bool)
	will, recipients, alertingOK := a.alerting("PATCH "+id, body)
	if !whole || !preventOK || !alertingOK {
		if !whole {
			a.unexpected(fmt.Sprintf("PATCH %s: budget_amount = %v, want a whole number", id, body["budget_amount"]))
		}
		if !preventOK {
			a.unexpected("PATCH " + id + ": prevent_further_usage is missing or not a boolean")
		}
		reply(http.StatusUnprocessableEntity, map[string]string{"message": "unexpected update body"})
		return
	}
	a.patches = append(a.patches, budgetPatch{id: id, body: body})
	b.amount, b.preventFurtherUsage, b.willAlert, b.alertRecipients = amount, prevent, will, recipients
	reply(http.StatusOK, map[string]any{"budget": b.response()})
}

// remove records the attempt before the lookup, so a second delete of the same
// budget shows up as a mismatch instead of a quiet 404.
func (a *budgetAPI) remove(w http.ResponseWriter, reply func(int, any), id string, raw []byte) {
	if len(raw) != 0 {
		a.unexpected("DELETE " + id + ": unexpected body " + logBody(raw))
		reply(http.StatusBadRequest, map[string]string{"message": "unexpected body"})
		return
	}
	a.deletes = append(a.deletes, id)
	if _, ok := a.budgets[id]; !ok {
		reply(http.StatusNotFound, map[string]string{"message": "Not Found"})
		return
	}
	delete(a.budgets, id)
	reply(http.StatusOK, map[string]any{"id": id})
}

// decode reads a JSON object and rejects keys outside the allowed set.
func (a *budgetAPI) decode(method string, raw []byte, allowed map[string]bool) (map[string]any, bool) {
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		a.unexpected(fmt.Sprintf("%s: body is not a JSON object: %v", method, err))
		return nil, false
	}
	for key := range body {
		if !allowed[key] {
			a.unexpected(fmt.Sprintf("%s: unexpected body key %q", method, key))
			return nil, false
		}
	}
	return body, true
}

func (a *budgetAPI) alerting(method string, body map[string]any) (bool, []string, bool) {
	raw, present := body["budget_alerting"]
	if !present {
		a.unexpected(method + ": body is missing budget_alerting")
		return false, nil, false
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		a.unexpected(method + ": budget_alerting is not an object")
		return false, nil, false
	}
	for key := range obj {
		if key != "will_alert" && key != "alert_recipients" {
			a.unexpected(fmt.Sprintf("%s: unexpected budget_alerting key %q", method, key))
			return false, nil, false
		}
	}
	will, willOK := obj["will_alert"].(bool)
	list, listPresent := obj["alert_recipients"]
	items, listOK := list.([]any)
	if !willOK || !listPresent || !listOK {
		a.unexpected(method + ": budget_alerting needs a boolean will_alert and an alert_recipients array")
		return false, nil, false
	}
	recipients := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			a.unexpected(method + ": budget_alerting.alert_recipients holds a non-string")
			return false, nil, false
		}
		recipients = append(recipients, s)
	}
	return will, recipients, true
}

// unexpected records why a request was refused. Callers still answer with an
// error status; the message reaches the test through problemsError.
func (a *budgetAPI) unexpected(msg string) {
	a.problems = append(a.problems, msg)
}

// problemsError reports every unexpected method or body. Call with a.mu held.
func (a *budgetAPI) problemsError() error {
	if len(a.problems) == 0 {
		return nil
	}
	return fmt.Errorf("fixture refused %d unexpected request(s): %s", len(a.problems), strings.Join(a.problems, "; "))
}

func logBody(raw []byte) string {
	if len(raw) == 0 {
		return "-"
	}
	return string(raw)
}

func wholeNumber(v any) (int64, bool) {
	f, ok := v.(float64)
	if !ok || f != float64(int64(f)) {
		return 0, false
	}
	return int64(f), true
}

func budgetConfig(base, sku string, amount int) string {
	return fmt.Sprintf(`provider "github-enterprise" {
  token    = "mock-token"
  base_url = %q
}

resource "github_enterprise_budget" "test" {
  provider = github-enterprise

  enterprise_slug       = "acme"
  budget_scope          = "organization"
  budget_entity_name    = "acme-org"
  budget_type           = "ProductPricing"
  budget_product_sku    = %q
  budget_amount         = %d
  prevent_further_usage = false
  alerts_enabled        = true
  alert_recipients      = ["octocat"]
}`, base, sku, amount)
}

// TestTerraformBudget drives the budget resource through the Terraform CLI and
// the plugin protocol against the loopback fixture: create, read back without
// writing, update the amount, import, replace on a SKU change and destroy. It
// needs no network and no credentials.
func TestTerraformBudget(t *testing.T) {
	requireTerraform(t)
	api, base := newBudgetAPI(t)

	// Requests served so far, so later steps can tell which step issued what.
	var requestsAfterCreate, requestsBeforeImport int
	// The import step's requests and its read answer. Import steps cannot run
	// Check, so the step after the import asserts this snapshot.
	var importRequests []string
	var importRead budgetRead

	initial := budgetConfig(base, "actions", 1000)
	updated := budgetConfig(base, "actions", 2000)
	replaced := budgetConfig(base, "packages", 2000)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories,
		CheckDestroy: func(_ *terraform.State) error {
			api.mu.Lock()
			defer api.mu.Unlock()
			if len(api.created) == 0 {
				return fmt.Errorf("the fixture never created a budget")
			}
			// The last ID must be gone and the fixture empty, not just the
			// Terraform state.
			last := strconv.Itoa(api.nextID)
			if _, ok := api.budgets[last]; ok {
				return fmt.Errorf("budget %s still exists after destroy", last)
			}
			if len(api.budgets) != 0 {
				return fmt.Errorf("fixture still holds budgets: %v", api.budgets)
			}
			// Exactly one deletion per created budget: no missed and no
			// repeated removal.
			counts := map[string]int{}
			for _, id := range api.deletes {
				counts[id]++
			}
			for _, id := range api.created {
				if counts[id] != 1 {
					return fmt.Errorf("budget %s was deleted %d times, want exactly 1 (deletes: %v)", id, counts[id], api.deletes)
				}
			}
			if len(api.deletes) != len(api.created) {
				return fmt.Errorf("delete attempts %v do not match created budgets %v", api.deletes, api.created)
			}
			if len(api.patches) != 1 {
				return fmt.Errorf("patches = %d, want only the amount update", len(api.patches))
			}
			return api.problemsError()
		},
		Steps: []resource.TestStep{
			// Create: composite identity and amount in state, and the fixture
			// stores the configured login it was sent.
			{Config: initial, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(budgetAddr, "id", "acme:1"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_id", "1"),
				resource.TestCheckResourceAttr(budgetAddr, "enterprise_slug", "acme"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_scope", "organization"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_entity_name", "acme-org"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_type", "ProductPricing"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_product_sku", "actions"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_amount", "1000"),
				resource.TestCheckResourceAttr(budgetAddr, "prevent_further_usage", "false"),
				resource.TestCheckResourceAttr(budgetAddr, "alerts_enabled", "true"),
				resource.TestCheckResourceAttr(budgetAddr, "alert_recipients.#", "1"),
				resource.TestCheckResourceAttr(budgetAddr, "alert_recipients.0", "octocat"),
				resource.TestCheckResourceAttr(budgetAddr, "consumed_amount", "12.5"),
				func(_ *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					requestsAfterCreate = len(api.requests)
					b := api.budgets["1"]
					if b == nil {
						return fmt.Errorf("budget 1 was not created")
					}
					if b.entityName != "acme-org" {
						return fmt.Errorf("stored entity name = %q, want the configured login", b.entityName)
					}
					return nil
				},
			)},
			// Reapplying the same configuration only reads, and the read that
			// answers with the visible name leaves the configured login and
			// the composite identity in place.
			{Config: initial, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(budgetAddr, "id", "acme:1"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_id", "1"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_entity_name", "acme-org"),
				func(_ *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if len(api.created) != 1 || len(api.patches) != 0 || len(api.deletes) != 0 {
						return fmt.Errorf("a repeated configuration wrote: created=%v patches=%d deletes=%v", api.created, len(api.patches), api.deletes)
					}
					for _, entry := range api.requests[requestsAfterCreate:] {
						if !strings.HasPrefix(entry, "GET ") {
							return fmt.Errorf("a repeated configuration sent a write: %s", entry)
						}
					}
					stored := api.budgets["1"]
					if stored == nil {
						return fmt.Errorf("budget 1 disappeared")
					}
					if api.lastRead.path != budgetPrefix+"/1" || api.lastRead.id != "1" {
						return fmt.Errorf("last read = %+v, want a read of %s/1", api.lastRead, budgetPrefix)
					}
					if api.lastRead.entityName != budgetVisibleEntityName {
						return fmt.Errorf("last read returned entity %q, want the visible name %q", api.lastRead.entityName, budgetVisibleEntityName)
					}
					if api.lastRead.entityName == stored.entityName {
						return fmt.Errorf("the read must answer with a display name distinct from the login")
					}
					return nil
				},
			)},
			// Changing only the amount updates in place: one PATCH on the
			// original ID carrying exactly the three mutable keys.
			{Config: updated, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(budgetAddr, "id", "acme:1"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_id", "1"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_amount", "2000"),
				func(_ *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if len(api.created) != 1 {
						return fmt.Errorf("the update recreated the budget: %v", api.created)
					}
					if len(api.patches) != 1 {
						return fmt.Errorf("patches = %d, want exactly 1", len(api.patches))
					}
					p := api.patches[0]
					if p.id != "1" {
						return fmt.Errorf("PATCH targeted %q, want the original ID 1", p.id)
					}
					if len(p.body) != 3 {
						return fmt.Errorf("PATCH body = %v, want exactly budget_amount, prevent_further_usage and budget_alerting", p.body)
					}
					if p.body["budget_amount"] != float64(2000) {
						return fmt.Errorf("PATCH budget_amount = %v, want 2000", p.body["budget_amount"])
					}
					if p.body["prevent_further_usage"] != false {
						return fmt.Errorf("PATCH prevent_further_usage = %v, want false", p.body["prevent_further_usage"])
					}
					alerting, ok := p.body["budget_alerting"].(map[string]any)
					if !ok || len(alerting) != 2 {
						return fmt.Errorf("PATCH budget_alerting = %v, want will_alert and alert_recipients", p.body["budget_alerting"])
					}
					if alerting["will_alert"] != true {
						return fmt.Errorf("PATCH will_alert = %v, want true", alerting["will_alert"])
					}
					recipients, ok := alerting["alert_recipients"].([]any)
					if !ok || len(recipients) != 1 || recipients[0] != "octocat" {
						return fmt.Errorf("PATCH alert_recipients = %v, want [octocat]", alerting["alert_recipients"])
					}
					return nil
				},
			)},
			// Import as acme:<budget_id>. Only the entity name may differ,
			// because the API answers with the display name. PreConfig marks
			// where the import's own requests start.
			{ResourceName: budgetAddr, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"budget_entity_name"},
				PreConfig: func() {
					api.mu.Lock()
					defer api.mu.Unlock()
					requestsBeforeImport = len(api.requests)
				},
				ImportStateIdFunc: func(state *terraform.State) (string, error) {
					p, err := primaryState(state, budgetAddr)
					if err != nil {
						return "", err
					}
					id := p.Attributes["budget_id"]
					if id == "" {
						return "", fmt.Errorf("budget_id is empty in state")
					}
					return "acme:" + id, nil
				}},
			// Changing only the SKU replaces: a second ID, the first removed
			// and no PATCH.
			{Config: replaced, PreConfig: func() {
				api.mu.Lock()
				defer api.mu.Unlock()
				importRequests = append([]string(nil), api.requests[requestsBeforeImport:]...)
				importRead = api.lastRead
			}, Check: resource.ComposeTestCheckFunc(
				resource.TestCheckResourceAttr(budgetAddr, "id", "acme:2"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_id", "2"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_product_sku", "packages"),
				resource.TestCheckResourceAttr(budgetAddr, "budget_amount", "2000"),
				func(_ *terraform.State) error {
					api.mu.Lock()
					defer api.mu.Unlock()
					if len(api.created) != 2 || api.created[0] != "1" || api.created[1] != "2" {
						return fmt.Errorf("created = %v, want [1 2]", api.created)
					}
					if len(api.deletes) != 1 || api.deletes[0] != "1" {
						return fmt.Errorf("deletes = %v, want [1]: the first budget must be removed", api.deletes)
					}
					if _, kept := api.budgets["1"]; kept {
						return fmt.Errorf("the first budget still exists")
					}
					next := api.budgets["2"]
					if next == nil || next.sku != "packages" {
						return fmt.Errorf("replacement budget missing or wrong SKU: %+v", next)
					}
					if len(api.patches) != 1 {
						return fmt.Errorf("the SKU change must not PATCH, patches = %d", len(api.patches))
					}
					return nil
				},
				// The import cannot run Check, so its read is asserted from the
				// requests the import step itself issued: the read composed
				// acme:1 and answered with the visible name.
				func(_ *terraform.State) error {
					if len(importRequests) == 0 {
						return fmt.Errorf("the import step sent no request")
					}
					for _, entry := range importRequests {
						if !strings.HasPrefix(entry, "GET "+budgetPrefix+"/1 body=") {
							return fmt.Errorf("the import sent %q, want only a read of %s/1", entry, budgetPrefix)
						}
					}
					if importRead.path != budgetPrefix+"/1" || importRead.id != "1" {
						return fmt.Errorf("the import read %+v, want %s/1: the read must compose acme:1", importRead, budgetPrefix)
					}
					if importRead.entityName != budgetVisibleEntityName {
						return fmt.Errorf("the import read returned entity %q, want the visible name %q", importRead.entityName, budgetVisibleEntityName)
					}
					return nil
				},
			)},
		},
	})
}
