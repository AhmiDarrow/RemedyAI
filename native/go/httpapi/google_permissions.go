package httpapi

import (
	"errors"
	"strings"
)

const (
	googleMailRead       = "mail_read"
	googleMailSend       = "mail_send"
	googleCalendarEvents = "calendar_events"
	googleCalendarRead   = "calendar_read"
)

var googlePermissionScopes = map[string]string{
	googleMailRead:       "https://www.googleapis.com/auth/gmail.readonly",
	googleMailSend:       "https://www.googleapis.com/auth/gmail.send",
	googleCalendarEvents: "https://www.googleapis.com/auth/calendar.events",
	googleCalendarRead:   "https://www.googleapis.com/auth/calendar.events.readonly",
}

func googleRequestedScopes(permissions []string) (string, error) {
	if len(permissions) == 0 || len(permissions) > len(googlePermissionScopes) {
		return "", permissionError{"Select at least one Google permission in Settings."}
	}
	scopes := []string{"openid", "email"}
	seen := make(map[string]bool, len(permissions))
	for _, permission := range permissions {
		scope, known := googlePermissionScopes[permission]
		if !known || seen[permission] {
			return "", permissionError{"Invalid Google permission selection."}
		}
		scopes = append(scopes, scope)
		seen[permission] = true
	}
	return strings.Join(scopes, " "), nil
}

// Google can spell the standard email scope as its full userinfo URL.
func googleScopeName(scope string) string {
	if scope == "https://www.googleapis.com/auth/userinfo.email" {
		return "email"
	}
	return scope
}

func googleCheckGrantedScope(granted, requested string) error {
	allowed := make(map[string]bool)
	for _, scope := range strings.Fields(requested) {
		allowed[googleScopeName(scope)] = true
	}
	didGrantCapability := false
	for _, scope := range strings.Fields(granted) {
		scope = googleScopeName(scope)
		if !allowed[scope] {
			return errors.New("Google granted access beyond the permissions selected. Remove the old grant in your Google Account and reconnect.")
		}
		for _, capabilityScope := range googlePermissionScopes {
			didGrantCapability = didGrantCapability || capabilityScope == scope
		}
	}
	if !didGrantCapability {
		return errors.New("Google did not grant any of the selected permissions.")
	}
	return nil
}

func (t googleTokens) permits(permission string) bool {
	scope := googlePermissionScopes[permission]
	for _, granted := range strings.Fields(t.Scope) {
		if granted == scope {
			return true
		}
	}
	return false
}
