package workflow

import (
	"errors"
	"strings"
	"testing"

	"github.com/Kuddev/sinapis/internal/ipa"
	"github.com/Kuddev/sinapis/internal/testfixture"
	"howett.net/plist"
)

func TestInstallMissingLibraries(t *testing.T) {
	for _, weak := range []bool{false, true} {
		kind := "load"
		if weak {
			kind = "weak"
		}
		image := testfixture.WithLoads(testfixture.MachO(false), kind+" @executable_path/Frameworks/libTest.dylib")
		const root = "Payload/Example.app/"
		input := testfixture.File(t, testfixture.Archive(t,
			testfixture.Entry{Name: root + "Info.plist", Data: testfixture.Plist(t, testfixture.Metadata(), plist.XMLFormat)},
			testfixture.Entry{Name: root + "Example", Data: image}))
		g := &scriptedGuest{install: installAcknowledgement("dev.sinapis.example")}
		result, err := Install(t.Context(), g, input, false, nil)
		if weak {
			if err != nil || !result.Installed || !strings.Contains(result.Warning, "libTest.dylib") {
				t.Fatal(result, err)
			}
		} else if !errors.Is(err, ipa.ErrMissingDependency) || !strings.Contains(err.Error(), root+"Frameworks/libTest.dylib") || len(g.calls) > 0 {
			t.Fatal(g.calls, err)
		}
	}
}
