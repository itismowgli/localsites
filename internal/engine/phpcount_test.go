package engine

import (
	"testing"

	"github.com/localsites/localsites/internal/config"
)

// A PHP version's project count decides whether the Overview lists it as stopped: only projects that
// LocalSites itself runs on PHP count.
func TestPHPSiteCount(t *testing.T) {
	site := func(on bool, runtime, served string) SiteView {
		return SiteView{Site: config.Site{Enabled: on, PHP: "8.4"}, Runtime: runtime, ServedBy: served}
	}
	got := phpSiteCount([]SiteView{
		site(true, "php", ""),
		site(false, "php", ""),
		site(true, "app", ""),
		site(true, "php", "valet"),
	})
	if len(got) != 1 || got["8.4"] != 1 {
		t.Fatalf("got %v, want 8.4: 1", got)
	}
}
