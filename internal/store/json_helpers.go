package store

import "encoding/json"

func jsonStringList(raw []byte) []string {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	_ = json.Unmarshal(raw, &out)
	return out
}

func jsonString(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var out string
	_ = json.Unmarshal(raw, &out)
	return out
}

func stringPolicy(policy any) string {
	raw, err := json.Marshal(policy)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

func jsonStringListBytes(values []string) []byte {
	if values == nil {
		return []byte("[]")
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

func jsonStringBytes(value string) []byte {
	raw, err := json.Marshal(value)
	if err != nil {
		return []byte(`""`)
	}
	return raw
}
