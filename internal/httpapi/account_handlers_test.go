package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestTenantAccountSwitchHTTP(t *testing.T) {
	c, platform := newTestClient(t)
	created := createTenant(t, c, "acctusr")
	id := tenantID(t, created)
	waitForStatus(t, c, id)

	type previewOut struct {
		Preview struct {
			Username   string `json:"username"`
			Valid      bool   `json:"valid"`
			Error      string `json:"error"`
			UserExists bool   `json:"user_exists"`
			HasData    bool   `json:"has_data"`
		} `json:"preview"`
	}

	var preview previewOut
	if code := c.json(http.MethodPost, "/api/tenants/"+itoa(id)+"/account/preview", map[string]any{"username": "newacct"}, &preview); code != http.StatusOK {
		t.Fatalf("preview = %d", code)
	}
	if !preview.Preview.Valid || preview.Preview.UserExists || preview.Preview.HasData {
		t.Fatalf("preview = %+v", preview.Preview)
	}

	var bad previewOut
	if code := c.json(http.MethodPost, "/api/tenants/"+itoa(id)+"/account/preview", map[string]any{"username": "acctusr"}, &bad); code != http.StatusOK {
		t.Fatalf("invalid preview = %d", code)
	}
	if bad.Preview.Valid || bad.Preview.Error == "" {
		t.Fatalf("invalid preview = %+v", bad.Preview)
	}

	var switched struct {
		Tenant struct {
			Username string `json:"username"`
			HomeDir  string `json:"home_dir"`
			Status   string `json:"status"`
		} `json:"tenant"`
	}
	if code := c.json(http.MethodPost, "/api/tenants/"+itoa(id)+"/account", map[string]any{"username": "newacct"}, &switched); code != http.StatusOK {
		t.Fatalf("switch = %d", code)
	}
	if switched.Tenant.Username != "newacct" || switched.Tenant.Status != "running" || switched.Tenant.HomeDir == "" {
		t.Fatalf("switched = %+v", switched.Tenant)
	}

	// An existing account is only reused once the caller confirms it.
	if err := platform.Sys.CreateUser(context.Background(), "existinguser", 0); err != nil {
		t.Fatal(err)
	}
	status, body := c.request(http.MethodPost, "/api/tenants/"+itoa(id)+"/account", map[string]any{"username": "existinguser"})
	if status != http.StatusConflict || !strings.Contains(string(body), "account_exists") {
		t.Fatalf("unconfirmed reuse = %d %s", status, body)
	}
	if code := c.json(http.MethodPost, "/api/tenants/"+itoa(id)+"/account", map[string]any{
		"username": "existinguser", "confirm_existing": true,
	}, &switched); code != http.StatusOK {
		t.Fatalf("confirmed reuse = %d", code)
	}
	if switched.Tenant.Username != "existinguser" {
		t.Fatalf("switched = %+v", switched.Tenant)
	}

	if code := c.json(http.MethodPost, "/api/tenants/"+itoa(id)+"/account", map[string]any{"username": "existinguser"}, nil); code != http.StatusBadRequest {
		t.Fatalf("same name = %d, want 400", code)
	}
	if code := c.json(http.MethodPost, "/api/tenants/999999/account/preview", map[string]any{"username": "xuser"}, nil); code != http.StatusNotFound {
		t.Fatalf("missing tenant preview = %d, want 404", code)
	}
}
