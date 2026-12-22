package lib

import (
	"context"
	"sort"
	"strconv"
	"time"
)

func (c *Client) systemPath(systemID, suffix string) (string, error) {
	if err := validateSystemID(systemID); err != nil {
		return "", err
	}
	return CloudBaseURL + "/api/v4/systems/" + systemID + suffix, nil
}

// flatten returns the values of a grouped v4 response in a stable key order.
func flatten[T any](groups map[string][]T) []T {
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []T
	for _, k := range keys {
		out = append(out, groups[k]...)
	}
	return out
}

// ListOpenAlarms returns the alarms currently open on a system.
func (c *Client) ListOpenAlarms(systemID string) ([]Alarm, error) {
	return c.ListOpenAlarmsCtx(context.Background(), systemID)
}

// ListOpenAlarmsCtx returns the alarms currently open on a system, respecting the context.
func (c *Client) ListOpenAlarmsCtx(ctx context.Context, systemID string) ([]Alarm, error) {
	url, err := c.systemPath(systemID, "/open_alarms")
	if err != nil {
		return nil, err
	}
	var r alarmsResponse
	if err := c.cloudGetCtx(ctx, url, &r); err != nil {
		return nil, err
	}
	return flatten(r.Alarms), nil
}

// ListOpenEvents returns the events currently open on a system.
func (c *Client) ListOpenEvents(systemID string) ([]Event, error) {
	return c.ListOpenEventsCtx(context.Background(), systemID)
}

// ListOpenEventsCtx returns the events currently open on a system, respecting the context.
func (c *Client) ListOpenEventsCtx(ctx context.Context, systemID string) ([]Event, error) {
	url, err := c.systemPath(systemID, "/open_events")
	if err != nil {
		return nil, err
	}
	var r eventsResponse
	if err := c.cloudGetCtx(ctx, url, &r); err != nil {
		return nil, err
	}
	return flatten(r.Events), nil
}

// ListEventTypes returns the account-wide catalog of alarm/event types with
// recommended actions. The endpoint is not per system.
func (c *Client) ListEventTypes() ([]EventType, error) {
	return c.ListEventTypesCtx(context.Background())
}

// ListEventTypesCtx returns the event type catalog, respecting the context.
func (c *Client) ListEventTypesCtx(ctx context.Context) ([]EventType, error) {
	var r eventTypesResponse
	if err := c.cloudGetCtx(ctx, CloudBaseURL+"/api/v4/systems/event_types", &r); err != nil {
		return nil, err
	}
	return flatten(r.EventTypes), nil
}

// EventTypeIndex indexes a catalog by event type ID.
func EventTypeIndex(types []EventType) map[int]EventType {
	m := make(map[int]EventType, len(types))
	for _, t := range types {
		m[t.EventTypeID] = t
	}
	return m
}

// ListAlarmHistory returns alarms in [start, end] (unix seconds). With cleared
// set it returns cleared alarms, otherwise still-active ones. The API defaults
// the window to a day when end is omitted.
func (c *Client) ListAlarmHistory(systemID string, start, end int64, cleared bool) ([]Alarm, error) {
	return c.ListAlarmHistoryCtx(context.Background(), systemID, start, end, cleared)
}

// ListAlarmHistoryCtx is ListAlarmHistory with a context.
func (c *Client) ListAlarmHistoryCtx(ctx context.Context, systemID string, start, end int64, cleared bool) ([]Alarm, error) {
	url, params, err := c.historyRequest(systemID, "/alarms", start, end)
	if err != nil {
		return nil, err
	}
	params["cleared"] = strconv.FormatBool(cleared)
	var r alarmsResponse
	if err := c.cloudGetWithParamsCtx(ctx, url, params, &r); err != nil {
		return nil, err
	}
	return flatten(r.Alarms), nil
}

// ListEventHistory returns events in [start, end] (unix seconds).
func (c *Client) ListEventHistory(systemID string, start, end int64) ([]Event, error) {
	return c.ListEventHistoryCtx(context.Background(), systemID, start, end)
}

// ListEventHistoryCtx is ListEventHistory with a context.
func (c *Client) ListEventHistoryCtx(ctx context.Context, systemID string, start, end int64) ([]Event, error) {
	url, params, err := c.historyRequest(systemID, "/events", start, end)
	if err != nil {
		return nil, err
	}
	var r eventsResponse
	if err := c.cloudGetWithParamsCtx(ctx, url, params, &r); err != nil {
		return nil, err
	}
	return flatten(r.Events), nil
}

func (c *Client) historyRequest(systemID, suffix string, start, end int64) (string, map[string]string, error) {
	url, err := c.systemPath(systemID, suffix)
	if err != nil {
		return "", nil, err
	}
	if end <= start {
		return "", nil, errBadWindow("end must be after start")
	}
	return url, map[string]string{
		"start_time": strconv.FormatInt(start, 10),
		"end_time":   strconv.FormatInt(end, 10),
	}, nil
}

type errBadWindow string

func (e errBadWindow) Error() string { return "invalid history window: " + string(e) }

// JWTExpiry returns the exp claim of a JWT without verifying its signature
// (display and warnings only).
func JWTExpiry(token string) (time.Time, error) { return parseJWTExpiry(token) }
