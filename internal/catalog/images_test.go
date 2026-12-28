package catalog

import (
	"bytes"
	"strings"
	"testing"
)

func TestRestoreImagesAreNotNativeRecipes(t *testing.T) {
	images, err := RestoreImages()
	if err != nil || len(images) != 18 {
		t.Fatalf("stock images: %d %v", len(images), err)
	}
	want := map[string]string{"27.2": "24B119", "27.0.1": "24A446", "27.0": "24A437", "26.6.2": "23G90", "26.0": "23A341"}
	for _, img := range images {
		if img.NativeInstall != (img.Version == "26.6.2") || img.Model != "iPhone17,3" || ValidateImageURL(img.URL) != nil ||
			!strings.HasSuffix(img.URL, "/"+img.Model+"_"+img.Version+"_"+img.Build+"_Restore.ipsw") {
			t.Fatal(img)
		}
		if build, ok := want[img.Version]; ok {
			if img.Build != build {
				t.Fatal(img)
			}
			delete(want, img.Version)
		}
	}
	if len(want) != 0 {
		t.Fatal("missing images", want)
	}
	images[0].URL = "changed"
	again, _ := RestoreImages()
	if again[0].URL == "changed" || again[0].Version != "27.2" {
		t.Fatal("not an owned newest-first list")
	}
	bad := bytes.Replace(bundledFirmware, []byte(again[0].URL), []byte("https://invalid.example/iPhone17,3_27.2_24B119_Restore.ipsw"), 1)
	if _, err := parseRestoreImages(bad); err == nil {
		t.Fatal("accepted a non-Apple URL")
	}
	for _, host := range []string{"windows", "linux"} {
		recipes, err := Installable("ios", host, "amd64")
		if err != nil || len(recipes) != 1 || recipes[0].Build != "23G90" || recipes[0].PCCBuild != "23E5207q" {
			t.Fatal(recipes, err)
		}
		for _, id := range []string{"27.0.1", "ios-iphone17-3-24a446-cloud-23e5207q"} {
			_, err := ResolveInstall("ios", host, "amd64", referenceModel, id)
			if err == nil || !strings.Contains(err.Error(), "24A446") || !strings.Contains(err.Error(), "26.6.2") {
				t.Fatalf("missing actionable diagnostic for %s: %v", id, err)
			}
		}
	}
}
