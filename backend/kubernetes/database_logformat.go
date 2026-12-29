package kubernetes

import (
	"encoding/json"
	"regexp"
	"strings"
)

// cnpgLogLine is the part of CNPG's JSON log lines that gets shown. Fields left
// out, such as the SQL of a failed statement, can carry credentials and are
// never written.
type cnpgLogLine struct {
	Level  string `json:"level"`
	Time   string `json:"ts"`
	Logger string `json:"logger"`
	Msg    string `json:"msg"`
	Error  string `json:"error"`
	Record *struct {
		Time     string `json:"log_time"`
		Severity string `json:"error_severity"`
		Message  string `json:"message"`
		Detail   string `json:"detail"`
		Hint     string `json:"hint"`
	} `json:"record"`
}

// formatCNPGLine turns a CNPG JSON log line into readable text. Anything else is
// returned as it is.
func formatCNPGLine(raw string) string {
	var line cnpgLogLine
	if json.Unmarshal([]byte(raw), &line) != nil || line.Msg == "" {
		return raw
	}

	if r := line.Record; r != nil && r.Message != "" {
		text := joinNonEmpty(r.Time, r.Severity, prefix(line.Logger), r.Message)
		if r.Detail != "" {
			text += " | detail: " + r.Detail
		}
		if r.Hint != "" {
			text += " | hint: " + r.Hint
		}
		return text
	}

	text := joinNonEmpty(line.Time, strings.ToUpper(line.Level), prefix(line.Logger), line.Msg)
	if line.Error != "" {
		text += ": " + line.Error
	}
	return text
}

func formatMongoDBLine(raw string) string {
	var line struct {
		Time struct {
			Date string `json:"$date"`
		} `json:"t"`
		Severity  string `json:"s"`
		Component string `json:"c"`
		Msg       string `json:"msg"`
		Attr      struct {
			Error json.RawMessage `json:"error"`
		} `json:"attr"`
	}
	if json.Unmarshal([]byte(raw), &line) != nil || line.Msg == "" {
		return raw
	}
	text := joinNonEmpty(line.Time.Date, line.Severity, prefix(line.Component), line.Msg)
	if reason := mongoDBError(line.Attr.Error); reason != "" {
		text += ": " + reason
	}
	return text
}

func mongoDBError(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var detailed struct {
		CodeName string `json:"codeName"`
		Message  string `json:"errmsg"`
	}
	if json.Unmarshal(raw, &detailed) != nil {
		return ""
	}
	return joinNonEmpty(detailed.CodeName, detailed.Message)
}

func prefix(logger string) string {
	if logger == "" {
		return ""
	}
	return logger + ":"
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, " ")
}

const redacted = "[redacted]"

// The patterns are narrow so that messages such as "password authentication
// failed" come through whole.
var credentialPatterns = []struct {
	match   *regexp.Regexp
	replace string
}{
	// SQL: PASSWORD 'secret', including a literal cut off by the end of the line.
	{regexp.MustCompile(`(?i)(password\s+)E?'(?:[^'\\]|\\.|'')*(?:'|$)`), "${1}'" + redacted + "'"},
	{regexp.MustCompile(`(?i)(password\s+)\$[a-z_]*\$.*`), "${1}" + redacted},
	// Connection strings and JSON: password=secret, "password":"secret".
	{regexp.MustCompile(`(?i)((?:password|passwd)(?:=|"\s*:\s*))(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s"',;&)}]+)`), "${1}" + redacted},
	// URLs: scheme://user:secret@host.
	{regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://[^\s:/@"']*:)[^\s/"']+@`), "${1}" + redacted + "@"},
	// Stored password hashes.
	{regexp.MustCompile(`SCRAM-SHA-256\$[A-Za-z0-9+/=:$]+|\bmd5[0-9a-f]{32}\b`), redacted},
}

// redactCredentials removes anything that looks like a credential, and the
// database's own password wherever it turns up.
func redactCredentials(text, password string) string {
	if password != "" {
		text = strings.ReplaceAll(text, password, redacted)
	}
	for _, p := range credentialPatterns {
		text = p.match.ReplaceAllString(text, p.replace)
	}
	return text
}
