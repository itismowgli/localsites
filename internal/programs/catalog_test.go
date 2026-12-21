package programs

import (
	"net/url"
	"regexp"
	"testing"
)

func TestCatalogEntries(t *testing.T) {
	hex := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, p := range Catalog {
		if !hex.MatchString(p.SHA256) || p.Size <= 0 || len(p.URLs) == 0 {
			t.Errorf("%s: size, checksum or address is wrong", p.ID)
		}
		for _, raw := range p.URLs {
			u, err := url.Parse(raw)
			if err != nil || u.Scheme != "https" {
				t.Errorf("%s: %s is not https", p.ID, raw)
			}
			if p.Maker == "php.net" && u.Hostname() != "downloads.php.net" {
				t.Errorf("%s: %s is not from php.net", p.ID, raw)
			}
		}
	}
}
