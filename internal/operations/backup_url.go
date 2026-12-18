package operations

import (
	"net/url"
	"regexp"
	"strings"
)

var safeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func databaseURLPart(raw, key string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch key {
	case "user":
		return parsed.User.Username()
	case "password":
		value, _ := parsed.User.Password()
		return value
	case "dbname":
		return strings.TrimPrefix(parsed.Path, "/")
	default:
		return ""
	}
}

func databaseURLUser(value string) string     { return databaseURLPart(value, "user") }
func databaseURLPassword(value string) string { return databaseURLPart(value, "password") }
func databaseURLName(value string) string     { return databaseURLPart(value, "dbname") }
