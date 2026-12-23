package httpapi

import (
	"reflect"
	"testing"
)

func TestServerConfigDiffPreservesTypedChangesAndAddedFields(t *testing.T) {
	oldValues := map[string]any{
		"protocol":    "tcp",
		"port":        1194,
		"persist_key": true,
	}
	newValues := map[string]any{
		"protocol":    "udp",
		"port":        1194,
		"persist_key": false,
		"max_clients": 64,
	}

	diff := serverConfigDiff(oldValues, newValues)
	got := make(map[string]map[string]any, len(diff))
	for _, item := range diff {
		field, ok := item["field"].(string)
		if !ok {
			t.Fatalf("diff field is not a string: %#v", item)
		}
		got[field] = item
	}

	if len(got) != 3 {
		t.Fatalf("diff = %#v, want three changed fields", diff)
	}
	for field, wantOld := range map[string]any{"protocol": "tcp", "persist_key": true, "max_clients": nil} {
		if !reflect.DeepEqual(got[field]["old"], wantOld) {
			t.Errorf("%s old = %#v, want %#v", field, got[field]["old"], wantOld)
		}
	}
	for field, wantNew := range map[string]any{"protocol": "udp", "persist_key": false, "max_clients": 64} {
		if !reflect.DeepEqual(got[field]["new"], wantNew) {
			t.Errorf("%s new = %#v, want %#v", field, got[field]["new"], wantNew)
		}
	}
}
