package store

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestServerRouteMarshalJSONIncludesCIDR(t *testing.T) {
	r := ServerRoute{Network: "172.16.20.0", Mask: "255.255.255.0"}
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if out["cidr"] != "172.16.20.0/24" {
		t.Fatalf("cidr = %v, want 172.16.20.0/24", out["cidr"])
	}
	if !strings.Contains(string(data), `"cidr":"172.16.20.0/24"`) {
		t.Fatalf("json missing cidr: %s", data)
	}
}
