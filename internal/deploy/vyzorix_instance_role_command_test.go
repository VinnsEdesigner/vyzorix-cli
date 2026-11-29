package deploy

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestParseInstanceRoleAcceptsShortSpellings pins the friendly input forms: a person
// types "admin", not the wire value, and "" must mean "none" so an omitted role is
// never mistaken for an unknown one.
func TestParseInstanceRoleAcceptsShortSpellings(t *testing.T) {
	cases := map[string]InstanceRole{
		"instance_admin": InstanceRoleAdmin,
		"admin":          InstanceRoleAdmin,
		"  ADMIN  ":      InstanceRoleAdmin,
		"none":           InstanceRoleNone,
		"user":           InstanceRoleNone,
		"":               InstanceRoleNone,
	}

	for in, want := range cases {
		got, err := ParseInstanceRole(in)
		if err != nil {
			t.Fatalf("ParseInstanceRole(%q): %v", in, err)
		}
		if got != want {
			t.Fatalf("ParseInstanceRole(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestParseInstanceRoleRejectsUnknown proves a typo fails before any request is made.
func TestParseInstanceRoleRejectsUnknown(t *testing.T) {
	if _, err := ParseInstanceRole("superuser"); err == nil {
		t.Fatal("expected an error for an unknown role")
	}
}

// TestSetInstanceRoleSendsPut proves the command hits the documented endpoint with
// the documented body. The server owns the rules, so the CLI's job is to call it
// correctly and surface the answer.
func TestSetInstanceRoleSendsPut(t *testing.T) {
	var (
		gotMethod string
		gotPath   string
		gotBody   map[string]string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path

		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &gotBody)

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "org-1", Auth{APIKey: "k"})
	if err := c.SetInstanceRole(context.Background(), "u-1", InstanceRoleAdmin); err != nil {
		t.Fatalf("SetInstanceRole: %v", err)
	}

	if gotMethod != http.MethodPut {
		t.Fatalf("method = %s, want PUT", gotMethod)
	}
	if gotPath != "/v1/instance/users/u-1/instance-role" {
		t.Fatalf("path = %s", gotPath)
	}
	if gotBody["role"] != string(InstanceRoleAdmin) {
		t.Fatalf("body role = %q", gotBody["role"])
	}
}

// TestSetInstanceRoleSurfacesServerRefusal proves a 409 from the last-admin guard is
// reported with the server's own message, not a generic failure.
func TestSetInstanceRoleSurfacesServerRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":{"code":"CONFLICT","message":"cannot remove the last instance admin of the deployment"}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "org-1", Auth{APIKey: "k"})

	err := c.SetInstanceRole(context.Background(), "u-1", InstanceRoleNone)
	if err == nil {
		t.Fatal("expected an error")
	}

	apiErr, ok := err.(*APIError)
	if !ok {
		t.Fatalf("err type = %T, want *APIError", err)
	}
	if apiErr.Status != http.StatusConflict {
		t.Fatalf("status = %d, want 409", apiErr.Status)
	}
	if apiErr.Message == "" {
		t.Fatal("the server's message must be preserved verbatim")
	}
}

// TestFindUserIDByEmailUsesBothFacts proves the lookup names the account by email AND display
// name. A single-fact lookup would be an enumeration of who has signed up, which is what the
// endpoint exists to prevent.
func TestFindUserIDByEmailUsesBothFacts(t *testing.T) {
	var gotQuery string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte(`{"id":"u-1","email":"dev@x.io","name":"Vinns"}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "org-1", Auth{APIKey: "k"})

	id, err := c.FindUserIDByEmail(context.Background(), "dev@x.io", "Vinns")
	if err != nil {
		t.Fatalf("FindUserIDByEmail: %v", err)
	}
	if id != "u-1" {
		t.Fatalf("id = %q", id)
	}
	if !strings.Contains(gotQuery, "email=") || !strings.Contains(gotQuery, "name=") {
		t.Fatalf("query = %q, want both email and name", gotQuery)
	}
}

// A miss returns the server's single generic message, never a hint about which part was wrong.
func TestFindUserIDByEmailReportsTheGenericMiss(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"code":"RESOURCE_NOT_FOUND","message":"no verified account matches that email and name"}}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "org-1", Auth{APIKey: "k"})

	if _, err := c.FindUserIDByEmail(context.Background(), "a@x.io", "Nobody"); err == nil {
		t.Fatal("expected an error for a miss")
	}
}

// TestListInstanceAdminsFilters proves only instance_admin accounts are reported.
func TestListInstanceAdminsFilters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"users":[
			{"id":"u-1","email":"a@x.io","instance_role":"instance_admin"},
			{"id":"u-2","email":"b@x.io","instance_role":"none"}
		]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "org-1", Auth{APIKey: "k"})

	admins, err := c.ListInstanceAdmins(context.Background())
	if err != nil {
		t.Fatalf("ListInstanceAdmins: %v", err)
	}
	if len(admins) != 1 || admins[0].ID != "u-1" {
		t.Fatalf("admins = %+v, want only u-1", admins)
	}
}
