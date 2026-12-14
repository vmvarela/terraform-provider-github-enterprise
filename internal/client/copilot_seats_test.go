package client

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestCopilotEnterpriseSeatsPagesAndPreservesFields(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.EscapedPath() != "/api/enterprises/acme%2Fcorp/copilot/billing/seats" || r.URL.Query().Get("per_page") != "100" {
			t.Errorf("unexpected request %s?%s", r.URL.EscapedPath(), r.URL.RawQuery)
		}
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", `<https://example.test/ignored?page=2>; rel="next"`)
			fmt.Fprint(w, `{"total_seats":1,"seats":[{"assignee":{"id":7,"login":"octocat"},"organization":null,"plan_type":"business","created_at":"2026-01-02T03:04:05Z","pending_cancellation_date":"2026-02-01"}]}`)
			return
		}
		fmt.Fprint(w, `{"total_seats":1,"seats":[{"assignee":{"id":8,"login":"hubot"},"organization":{"id":9,"node_id":"O_kgDOB","login":"octo-org","url":"https://api.github.test/orgs/octo-org"},"created_at":"2026-01-03T03:04:05Z"}]}`)
	})
	got, total, err := c.CopilotEnterpriseSeats(context.Background(), "acme/corp")
	if err != nil || len(got) != 2 || total != 1 || calls != 2 {
		t.Fatalf("got=%+v total=%d calls=%d err=%v", got, total, calls, err)
	}
	if !got[0].AssigneePresent || got[0].Organization != nil || got[0].PendingCancellationDate == nil || *got[0].PendingCancellationDate != "2026-02-01" {
		t.Fatalf("fields not preserved: %+v", got[0])
	}
	if !got[1].AssigneePresent || got[1].Organization == nil || *got[1].Organization != "octo-org" || got[1].UserID != 8 {
		t.Fatalf("fields not decoded: %+v", got[1])
	}
}

func TestCopilotEnterpriseSeatsEmptyList(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"total_seats":0,"seats":[]}`) })
	got, total, err := c.CopilotEnterpriseSeats(context.Background(), "acme")
	if err != nil || got == nil || len(got) != 0 || total != 0 {
		t.Fatalf("got=%v total=%d err=%v", got, total, err)
	}
}

func TestCopilotEnterpriseSeatsRejectsPositiveTotalWithoutDetails(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"total_seats":1,"seats":[]}`)
	})
	got, _, err := c.CopilotEnterpriseSeats(context.Background(), "acme")
	if err == nil || got != nil {
		t.Fatalf("got=%v err=%v; expected positive total with no details to fail", got, err)
	}
}

func TestCopilotEnterpriseSeatsPreservesMissingAssigneeForOrganizationFiltering(t *testing.T) {
	for _, seat := range []string{
		`{"assignee":null,"organization":null,"created_at":"now"}`,
		`{"organization":{"login":"other-org"},"created_at":"now"}`,
	} {
		t.Run(seat, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"total_seats":1,"seats":[%s]}`, seat)
			})
			got, _, err := c.CopilotEnterpriseSeats(context.Background(), "acme")
			if err != nil || len(got) != 1 || got[0].AssigneePresent {
				t.Fatalf("got=%+v err=%v; expected row preserved for caller filtering", got, err)
			}
		})
	}
}

func TestCopilotEnterpriseSeatsRejectsIncompleteSeat(t *testing.T) {
	for _, seat := range []string{
		`{"assignee":{"id":"bad","login":"octocat"},"organization":null,"created_at":"now"}`,
		`{"assignee":false,"organization":null,"created_at":"now"}`,
		`{"assignee":{"id":1},"created_at":"now"}`,
		`{"assignee":{"id":1,"login":"octocat"},"organization":{},"created_at":"now"}`,
		`{"assignee":{"id":1,"login":"octocat"},"organization":{"id":9},"created_at":"now"}`,
		`{"assignee":{"id":1,"login":"octocat"},"organization":"octo-org","created_at":"now"}`,
		`{"assignee":{"id":1,"login":"octocat"},"organization":null}`,
		`null`,
	} {
		t.Run(seat, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"total_seats":1,"seats":[%s]}`, seat)
			})
			if got, _, err := c.CopilotEnterpriseSeats(context.Background(), "acme"); err == nil || got != nil {
				t.Fatalf("got=%v err=%v", got, err)
			}
		})
	}
}

func TestCopilotEnterpriseSeatsPageErrorReturnsNoPartialResults(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", `<https://example.test/?page=2>; rel="next"`)
			fmt.Fprint(w, `{"total_seats":1,"seats":[{"assignee":{"id":1,"login":"octocat"},"organization":null,"created_at":"now"}]}`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"message":"private response detail"}`)
	})
	got, _, err := c.CopilotEnterpriseSeats(context.Background(), "acme")
	if err == nil || got != nil || strings.Contains(err.Error(), "private response detail") {
		t.Fatalf("got=%v err=%v", got, err)
	}
}

func TestCopilotEnterpriseSeatsRejectsChangedTotal(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "1" {
			w.Header().Set("Link", `<https://example.test/?page=2>; rel="next"`)
			fmt.Fprint(w, `{"total_seats":1,"seats":[{"assignee":{"id":1,"login":"octocat"},"organization":null,"created_at":"now"}]}`)
			return
		}
		fmt.Fprint(w, `{"total_seats":2,"seats":[{"assignee":{"id":2,"login":"hubot"},"organization":null,"created_at":"now"}]}`)
	})
	got, _, err := c.CopilotEnterpriseSeats(context.Background(), "acme")
	if err == nil || got != nil {
		t.Fatalf("got=%v err=%v; expected changed total to fail without partial results", got, err)
	}
}
