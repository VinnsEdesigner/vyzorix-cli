package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// InstanceRole is a user's authority over the whole deployment, as opposed to one
// organisation. It mirrors the server's enum: "instance_admin" or "none".
type InstanceRole string

const (
	// InstanceRoleAdmin can administer the deployment: lockout, impersonation, and
	// account disable/delete across every organisation.
	InstanceRoleAdmin InstanceRole = "instance_admin"
	// InstanceRoleNone is an ordinary account.
	InstanceRoleNone InstanceRole = "none"
)

// Valid reports whether the value is one the server accepts.
func (r InstanceRole) Valid() bool {
	return r == InstanceRoleAdmin || r == InstanceRoleNone
}

// ParseInstanceRole maps a user-supplied string to a role, accepting the common
// short spellings so a person does not have to remember the wire value.
func ParseInstanceRole(s string) (InstanceRole, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "instance_admin", "admin":
		return InstanceRoleAdmin, nil
	case "none", "user", "":
		return InstanceRoleNone, nil
	default:
		return "", fmt.Errorf("unknown role %q: use instance_admin or none", s)
	}
}

// InstanceAdmin is one deployment administrator.
type InstanceAdmin struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// SetInstanceRole grants or revokes a user's deployment-wide authority.
//
// The server enforces the rules — no self-changes, never the last admin — and its
// refusal comes back as an *APIError whose message is printed verbatim, so the CLI
// never invents its own explanation for a rule it does not own.
func (c *Client) SetInstanceRole(ctx context.Context, userID string, role InstanceRole) error {
	body, err := json.Marshal(map[string]string{"role": string(role)})
	if err != nil {
		return err
	}

	path := "/v1/instance/users/" + url.PathEscape(userID) + "/instance-role"

	return c.do(ctx, http.MethodPut, path, body, "application/json", nil)
}

// FindUserIDByEmail resolves an address to a user id.
//
// The instance-role endpoint takes an id, but an operator knows the address and name. Both
// are required: a single-fact lookup would let a caller enumerate who has signed up.
func (c *Client) FindUserIDByEmail(ctx context.Context, email, name string) (string, error) {
	path := fmt.Sprintf("/v1/instance/users/lookup?email=%s&name=%s", url.QueryEscape(email), url.QueryEscape(name))

	// The endpoint answers with ONE account or a 404. A list would mean the caller could
	// enumerate who has signed up, which is exactly what it is built not to allow.
	var out struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}

	if err := c.do(ctx, http.MethodGet, path, nil, "", &out); err != nil {
		return "", err
	}

	if out.ID == "" {
		return "", fmt.Errorf("no verified account matches that email and name")
	}

	return out.ID, nil
}

// ListInstanceAdmins returns the deployment's administrators.
//
// It reads the deployment-wide listing, which is instance-scoped and therefore
// reachable by an API key; the org-scoped /v1/auth/admin/users is cookie-only.
func (c *Client) ListInstanceAdmins(ctx context.Context) ([]InstanceAdmin, error) {
	path := "/v1/instance/admins"

	var out struct {
		Users []struct {
			ID           string `json:"id"`
			Email        string `json:"email"`
			InstanceRole string `json:"instance_role"`
		} `json:"users"`
	}

	if err := c.do(ctx, http.MethodGet, path, nil, "", &out); err != nil {
		return nil, err
	}

	admins := make([]InstanceAdmin, 0, len(out.Users))
	for _, u := range out.Users {
		if u.InstanceRole == string(InstanceRoleAdmin) {
			admins = append(admins, InstanceAdmin{ID: u.ID, Email: u.Email})
		}
	}

	return admins, nil
}
