package modules

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vex-language/vex-lang/compiler/diag"
)

const nativeHeader = "[package]\nname = \"maps\"\nowns = [\"maps\"]\n\n"

func TestParseNative(t *testing.T) {
	src := nativeHeader + `[native.ios]
swift-packages = [
    { url = "https://github.com/googlemaps/ios-maps-sdk", version = "10.4.0", products = ["GoogleMaps"] },
]
sources = ["platform/ios/**/*.swift", "platform/ios/*.m", "platform/ios/include"]
frameworks = ["CoreLocation"]
register = "VXMapsRegister"
min-ios = "16.0"
licenses = ["platform/ios/NOTICE"]
env = { MAPS_IOS_KEY = "maps.ios-key" }

[native.ios.info-plist]
NSLocationWhenInUseUsageDescription = "${location_usage}"
UIBackgroundModes = ["location"]
GMSKeys = { list = ["${location_usage}", { inner = "${ci}" }] }

[native.ios.placeholders]
location_usage = "maps.location-usage"
ci = "$CI_USAGE"

[native.android]
dependencies = [
    { coordinate = "com.google.android.gms:play-services-maps", version = "19.2.0" },
]
sources = ["platform/android/kotlin"]
proguard = ["platform/android/proguard-rules.pro"]
register = "org.example.maps.Registrant"
min-sdk = 23

[native.android.manifest]
permissions = ["android.permission.ACCESS_FINE_LOCATION"]
features = ["android.hardware.location.gps"]

[native.android.manifest.meta-data]
"com.google.android.geo.API_KEY" = "${mapsKey}"

[native.android.placeholders]
mapsKey = "maps.android-key"
ciKey = "$CI_MAPS_KEY"

[native.android.env]
MAPS_ANDROID_KEY = "maps.android-key"
`
	p, errs := ParseProject(diag.NewFile("package.toml", src))
	if len(errs) > 0 {
		t.Fatalf("errors: %s", formatErrors(errs))
	}
	data, _ := json.Marshal(p.Native)
	want := `{"ios":{"swift-packages":[{"url":"https://github.com/googlemaps/ios-maps-sdk","version":"10.4.0","products":["GoogleMaps"]}],` +
		`"sources":["platform/ios/**/*.swift","platform/ios/*.m","platform/ios/include"],"frameworks":["CoreLocation"],` +
		`"info-plist":{"GMSKeys":{"list":["${location_usage}",{"inner":"${ci}"}]},"NSLocationWhenInUseUsageDescription":"${location_usage}","UIBackgroundModes":["location"]},` +
		`"register":"VXMapsRegister","placeholders":{"ci":"$CI_USAGE","location_usage":"maps.location-usage"},"min-ios":"16.0","licenses":["platform/ios/NOTICE"],"env":{"MAPS_IOS_KEY":"maps.ios-key"}},` +
		`"android":{"dependencies":[{"coordinate":"com.google.android.gms:play-services-maps","version":"19.2.0"}],` +
		`"sources":["platform/android/kotlin"],"manifest":{"permissions":["android.permission.ACCESS_FINE_LOCATION"],` +
		`"features":["android.hardware.location.gps"],"meta-data":{"com.google.android.geo.API_KEY":"${mapsKey}"}},` +
		`"placeholders":{"ciKey":"$CI_MAPS_KEY","mapsKey":"maps.android-key"},"proguard":["platform/android/proguard-rules.pro"],` +
		`"register":"org.example.maps.Registrant","min-sdk":23,"env":{"MAPS_ANDROID_KEY":"maps.android-key"}}}`
	if string(data) != want {
		t.Errorf("native:\n got %s\nwant %s", data, want)
	}

	// Tables may also be written inline.
	p, errs = ParseProject(diag.NewFile("package.toml", nativeHeader+"[native.android]\nmanifest = { permissions = [\"android.permission.INTERNET\"], meta-data = { \"a.b\" = true } }\n"))
	if len(errs) > 0 || p.Native.Android.Manifest.MetaData["a.b"] != "true" || p.Native.IOS != nil {
		t.Errorf("inline: %+v %s", p.Native, formatErrors(errs))
	}

	// A package without native sections has none.
	if p, _ := ParseProject(diag.NewFile("package.toml", nativeHeader)); p.Native != nil {
		t.Errorf("no sections: %+v", p.Native)
	}
}

func TestNativeErrors(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"[native]\n", "5:1: unknown section [native]"},
		{"[native.web]\n", "5:1: unknown section [native.web]"},
		{"[native.ios]\nbogus = 1\n", "6:1: unknown key 'bogus' in [native.ios]"},
		{"[native.android.manifest]\nservices = []\n", "6:1: unknown key 'services' in [native.android.manifest]"},
		{"[native.ios]\nsources = \"a.swift\"\n", "6:11: the value of 'sources' must be a list"},
		{"[native.ios]\nsources = [\"../x.swift\"]\n", "6:12: '../x.swift' is outside the package"},
		{"[native.ios]\nsources = [\"/abs/x.swift\"]\n", "6:12: '/abs/x.swift' is outside the package"},
		{"[native.ios]\nsources = [\"a/b.kt\"]\n", "6:12: 'a/b.kt' isn't a .swift, .m, .h file"},
		{"[native.android]\nsources = [\n    \"ok.kt\",\n    \"x/[.kt\",\n]\n", "8:5: 'x/[.kt' isn't a valid glob"},
		{"[native.ios]\nmin-ios = 16\n", "6:11: the value of 'min-ios' must be a string in quotes"},
		{"[native.ios]\nmin-ios = \"sixteen\"\n", "6:11: 'sixteen' isn't an iOS version"},
		{"[native.ios]\nregister = \"Bad-Name\"\n", "6:12: 'Bad-Name' isn't a function name"},
		{"[native.ios]\nframeworks = [\"-framework UIKit\"]\n", "6:15: '-framework UIKit' isn't a framework name"},
		{"[native.ios]\ninfo-plist = \"x\"\n", "6:14: the value of 'info-plist' must be a table"},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\", version = \"^1.2.0\", products = [\"P\"] }]\n", "6:56: '^1.2.0' is a range; native versions are exact, such as \"1.2.0\""},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\", version = \"~1.2\", products = [\"P\"] }]\n", "'~1.2' is a range"},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\", version = \">=1.0.0 <2.0.0\", products = [\"P\"] }]\n", "'>=1.0.0 <2.0.0' is a range"},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\", version = \"1.2\", products = [\"P\"] }]\n", "'1.2' isn't an exact version; Swift packages take major.minor.patch"},
		{"[native.ios]\nswift-packages = [{ url = \"not a url\", version = \"1.2.0\", products = [\"P\"] }]\n", "6:27: 'not a url' isn't a URL"},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\" }]\n", "6:19: a Swift package needs version, products"},
		{"[native.ios]\nswift-packages = [{ url = \"https://x.dev/p\", version = \"1.0.0\", products = [\"P\"], branch = \"main\" }]\n", "unknown key 'branch' in a Swift package"},
		{"[native.ios]\nswift-packages = [\"https://x.dev/p\"]\n", "6:19: the value of 'swift-packages' must be a table"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b:1.0\", version = \"1.0\" }]\n", "6:32: 'a:b:1.0' isn't a Maven coordinate"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b\", version = \"1.+\" }]\n", "6:49: '1.+' is a dynamic version"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b\", version = \"[1.0,2.0)\" }]\n", "'[1.0,2.0)' is a range"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b\", version = \"latest.release\" }]\n", "is a dynamic version"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b\" }]\n", "6:17: a dependency needs version"},
		{"[native.android]\ndependencies = [{ coordinate = \"a:b\", version = \"1.0\" }, { coordinate = \"a:b\", version = \"2.0\" }]\n", "the dependency a:b is listed twice"},
		{"[native.android]\nmin-sdk = \"23\"\n", "6:11: the value of 'min-sdk' must be an SDK level"},
		{"[native.android]\nregister = \"org.example.\"\n", "'org.example.' isn't a Kotlin class name"},
		{"[native.android]\nproguard = [\"rules/*.pro\"]\n", "'rules/*.pro' must name one file, not a glob"},
		{"[native.android.manifest]\npermissions = [\"bad permission\"]\n", "'bad permission' isn't a permission name"},
		{"[native.android.manifest.meta-data]\n\"a.key\" = \"${missing}\"\n", "6:12: the placeholder 'missing' isn't declared"},
		{"[native.android.placeholders]\nk = \"other.key\"\n", "6:5: the package doesn't own [other]"},
		{"[native.ios.placeholders]\nk = \"other.key\"\n", "6:5: the package doesn't own [other]"},
		{"[native.ios.placeholders]\nk = \"$1BAD\"\n", "'$1BAD' isn't an environment variable"},
		{"[native.ios.placeholders]\n\"bad-name\" = \"maps.k\"\n", "'bad-name' isn't a placeholder name"},
		{"[native.ios.info-plist]\nNSCameraUsageDescription = \"${usage}\"\n", "6:29: the placeholder 'usage' isn't declared"},
		{"[native.ios]\ninfo-plist = { A = [\"x\", { b = \"${deep}\" }] }\n", "the placeholder 'deep' isn't declared"},
		{"[native.ios.info-plist]\nA = \"${k}\"\n\n[native.android.placeholders]\nk = \"maps.k\"\n", "6:6: the placeholder 'k' isn't declared"},
		{"[native.android.placeholders]\nk = \"$1BAD\"\n", "'$1BAD' isn't an environment variable"},
		{"[native.ios]\nenv = { KEY = \"nokey\" }\n", "'nokey' isn't a key of a section"},
		{"[native.ios]\nenv = { \"BAD-NAME\" = \"maps.k\" }\n", "'BAD-NAME' isn't an environment variable name"},
		{"[native.ios]\nlicenses = [\"../LICENSE\"]\n", "'../LICENSE' is outside the package"},
		{"[native.ios]\nsources = [\"a.swift\", \"a.swift\"]\n", "'a.swift' is listed twice in 'sources'"},
		{"[native.ios]\nenv = { A = \"maps.k\" }\n\n[native.ios.env]\nB = \"maps.k\"\n", "8:1: 'env' is already set on line 6"},
		{"[native.ios]\nmin-ios = \"16.0\"\nmin-ios = \"17.0\"\n", "7:1: 'min-ios' is already set on line 6"},
	} {
		_, errs := ParseProject(diag.NewFile("package.toml", nativeHeader+tt.src))
		got := formatErrors(errs)
		if !strings.Contains(got, tt.want) {
			t.Errorf("%s:\n got %q\nwant %q", tt.src, got, tt.want)
		}
	}
	// A package can't own [native], which vex reads itself.
	_, errs := ParseProject(diag.NewFile("package.toml", "[package]\nname = \"ui\"\nowns = [\"native\"]\n"))
	if got := formatErrors(errs); !strings.Contains(got, "a package can't own [native]") {
		t.Errorf("owns native: %q", got)
	}
}
