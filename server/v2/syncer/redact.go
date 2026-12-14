package syncer

import "regexp"

var secrets = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN [^-\n]*PRIVATE KEY-----.*?-----END [^-\n]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]+|ghp_[A-Za-z0-9_]+|gho_[A-Za-z0-9_]+|AKIA[0-9A-Z]{16})\b`),
}

func redact(s string) string {
	for _, r := range secrets {
		s = r.ReplaceAllString(s, "[REDACTED_SECRET]")
	}
	return s
}
