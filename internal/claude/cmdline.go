package claude

import "strings"

// SplitCommandLine splits a Windows command line the way CommandLineToArgvW
// (and so Chromium) does: whitespace separates arguments, double quotes group,
// 2n backslashes before a quote become n backslashes and the quote toggles
// quoting, 2n+1 backslashes before a quote become n backslashes and a literal
// quote; other backslashes are literal.
func SplitCommandLine(s string) []string {
	var args []string
	var cur strings.Builder
	inQuotes, have := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\':
			n := 0
			for i < len(s) && s[i] == '\\' {
				n++
				i++
			}
			if i < len(s) && s[i] == '"' {
				cur.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					cur.WriteByte('"')
				} else {
					inQuotes = !inQuotes
				}
			} else {
				cur.WriteString(strings.Repeat(`\`, n))
				i--
			}
			have = true
		case c == '"':
			// A doubled quote inside quotes is a literal quote.
			if inQuotes && i+1 < len(s) && s[i+1] == '"' {
				cur.WriteByte('"')
				i++
			} else {
				inQuotes = !inQuotes
			}
			have = true
		case (c == ' ' || c == '\t') && !inQuotes:
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteByte(c)
			have = true
		}
	}
	if have {
		args = append(args, cur.String())
	}
	return args
}

// flagValue returns the value of --name=value in args, and whether it is there.
func flagValue(args []string, name string) (string, bool) {
	prefix := "--" + name + "="
	for _, a := range args {
		if strings.HasPrefix(strings.ToLower(a), prefix) {
			return a[len(prefix):], true
		}
	}
	return "", false
}

// hasFlagPrefix reports whether any argument starts with --name (with or
// without a value).
func hasFlagPrefix(args []string, name string) bool {
	for _, a := range args {
		if strings.HasPrefix(strings.ToLower(a), "--"+name) {
			return true
		}
	}
	return false
}
