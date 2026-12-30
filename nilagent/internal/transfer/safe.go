package transfer

import (
	"bytes"
	"path"
	"slices"
	"strings"
)

// Public reports whether a file may be put under a public link of our domain by
// anyone but the owner: no page, no drawing with scripts, no script or program,
// whatever its name says. Archives pass and are never unpacked.
func Public(f File) bool {
	ext := strings.ToLower(path.Ext(f.Name))
	if slices.Contains([]string{".html", ".htm", ".xhtml", ".mhtml", ".shtml", ".svg", ".svgz", ".xml", ".js", ".mjs", ".sh",
		".bash", ".bat", ".cmd", ".ps1", ".vbs", ".php", ".py", ".pl", ".exe", ".msi", ".scr", ".com", ".dll", ".so", ".apk",
		".aab", ".ipa", ".jar", ".dmg", ".pkg", ".deb", ".rpm", ".appimage", ".hta", ".lnk", ".reg", ".swf"}, ext) {
		return false
	}
	start, err := head(f.Path)
	if err != nil {
		return false
	}
	for _, magic := range [][]byte{[]byte("MZ"), []byte("\x7fELF"), []byte("#!"), {0xfe, 0xed, 0xfa, 0xce}, {0xfe, 0xed, 0xfa, 0xcf},
		{0xcf, 0xfa, 0xed, 0xfe}, {0xca, 0xfe, 0xba, 0xbe}, []byte("dex\n")} {
		if bytes.HasPrefix(start, magic) {
			return false
		}
	}
	low := bytes.ToLower(start)
	for _, mark := range []string{"<html", "<!doctype html", "<svg", "<script", "<iframe"} {
		if bytes.Contains(low, []byte(mark)) {
			return false
		}
	}
	return !strings.HasPrefix(f.Type, "text/html") && !strings.HasPrefix(f.Type, "text/xml")
}
