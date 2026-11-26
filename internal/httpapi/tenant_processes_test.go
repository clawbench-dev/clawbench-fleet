package httpapi

import (
	"net/http"
	"testing"
)

func TestTenantProcessesEndpoint(t *testing.T) {
	c, _ := newTestClient(t)
	created := createTenant(t, c, "alice")
	id := tenantID(t, created)
	waitForStatus(t, c, id)

	var out struct {
		Items []struct {
			PID     int    `json:"pid"`
			Command string `json:"command"`
		} `json:"items"`
	}
	if status := c.json(http.MethodGet, "/api/tenants/"+itoa(id)+"/processes", nil, &out); status != http.StatusOK {
		t.Fatalf("status = %d", status)
	}
	if len(out.Items) != 1 || out.Items[0].Command == "" {
		t.Fatalf("items = %+v", out.Items)
	}
	if status := c.json(http.MethodGet, "/api/tenants/not-a-number/processes", nil, nil); status != http.StatusBadRequest {
		t.Fatalf("bad id = %d", status)
	}
	if status := c.json(http.MethodGet, "/api/tenants/99999/processes", nil, nil); status != http.StatusNotFound {
		t.Fatalf("missing tenant = %d", status)
	}
}
