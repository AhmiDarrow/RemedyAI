package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

func TestLifeTaskProbeReportsManualContinuation(t *testing.T) {
	s, _ := newPartnerTestServer(t)
	const sessionID = "shopping"
	s.lifeHub.Publish(map[string]any{
		"status": "need_you",
		"handoff": map[string]any{
			"kind":       "captcha",
			"paused_url": "https://example.com/challenge",
		},
	}, sessionID)

	code, blocked := doPartnerReq(t, s, http.MethodPost, "/api/life-tasks/probe",
		`{"session_id":"shopping","rail_ready":true,"page_text":"Verify you are human","url":"https://example.com/challenge"}`)
	if code != http.StatusOK || blocked["cleared"] != false ||
		!strings.Contains(asString(blocked["spoken"]), "ask Remedy to continue") {
		t.Fatalf("blocked response: %d %#v", code, blocked)
	}

	code, cleared := doPartnerReq(t, s, http.MethodPost, "/api/life-tasks/probe",
		`{"session_id":"shopping","rail_ready":true,"page_text":"Available products","url":"https://example.com/products"}`)
	if code != http.StatusOK || cleared["cleared"] != true || cleared["resumed"] != false ||
		!strings.Contains(asString(cleared["spoken"]), "Ask Remedy to continue") {
		t.Fatalf("cleared response: %d %#v", code, cleared)
	}
	if task := s.lifeHub.Current(sessionID); task["status"] != "approved" {
		t.Fatalf("cleared task: %#v", task)
	}
}
