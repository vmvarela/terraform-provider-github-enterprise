package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/go-github/v93/github"
)

// CopilotEnterpriseSeat is one enterprise seat detail, including its granting organization.
type CopilotEnterpriseSeat struct {
	AssigneePresent         bool
	UserID                  int64
	Login                   string
	Organization            *string
	PlanType                *string
	CreatedAt               string
	PendingCancellationDate *string
}

type copilotSeatWire struct {
	Assignee                *github.User    `json:"assignee"`
	Organization            json.RawMessage `json:"organization"`
	PlanType                *string         `json:"plan_type"`
	CreatedAt               string          `json:"created_at"`
	PendingCancellationDate *string         `json:"pending_cancellation_date"`
}

type copilotOrganizationWire struct {
	Login *string `json:"login"`
}

type copilotSeatsPage struct {
	Seats      []json.RawMessage `json:"seats"`
	TotalSeats *int64            `json:"total_seats"`
}

func (c *Client) CopilotEnterpriseSeats(ctx context.Context, enterprise string) ([]*CopilotEnterpriseSeat, int64, error) {
	path := "enterprises/" + seg(enterprise) + "/copilot/billing/seats"
	var total int64
	seats, err := paginate(func(page int) ([]*CopilotEnterpriseSeat, int, error) {
		var out copilotSeatsPage
		resp, err := c.request(ctx, http.MethodGet, path+"?"+url.Values{"page": {strconv.Itoa(page)}, "per_page": {"100"}}.Encode(), nil, &out)
		if err != nil {
			var apiErr *APIError
			if errors.As(err, &apiErr) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, 0, err
			}
			return nil, 0, fmt.Errorf("GitHub returned an invalid Copilot seats response")
		}
		if out.Seats == nil || out.TotalSeats == nil || *out.TotalSeats < 0 {
			return nil, 0, fmt.Errorf("GitHub returned an incomplete Copilot seats response")
		}
		if page == 1 {
			total = *out.TotalSeats
		} else if *out.TotalSeats != total {
			return nil, 0, fmt.Errorf("GitHub returned inconsistent Copilot seats totals")
		}
		items := make([]*CopilotEnterpriseSeat, 0, len(out.Seats))
		for _, raw := range out.Seats {
			var wire copilotSeatWire
			if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &wire) != nil ||
				wire.CreatedAt == "" || len(wire.Organization) == 0 {
				return nil, 0, fmt.Errorf("GitHub returned an incomplete Copilot seat")
			}
			var org *string
			if string(wire.Organization) != "null" {
				var value copilotOrganizationWire
				if json.Unmarshal(wire.Organization, &value) != nil || value.Login == nil || *value.Login == "" {
					return nil, 0, fmt.Errorf("GitHub returned an invalid Copilot seat organization")
				}
				org = value.Login
			}
			seat := &CopilotEnterpriseSeat{
				Organization: org,
				PlanType:     wire.PlanType, CreatedAt: wire.CreatedAt,
				PendingCancellationDate: wire.PendingCancellationDate,
			}
			if wire.Assignee != nil {
				seat.AssigneePresent = true
				if wire.Assignee.ID != nil {
					seat.UserID = *wire.Assignee.ID
				}
				if wire.Assignee.Login != nil {
					seat.Login = *wire.Assignee.Login
				}
			}
			items = append(items, seat)
		}
		next, err := nextPage(resp, page)
		return items, next, err
	})
	if err != nil {
		return nil, 0, err
	}
	if total > 0 && len(seats) == 0 {
		return nil, 0, fmt.Errorf("GitHub returned a positive Copilot seats total with no seat details")
	}
	return seats, total, nil
}
