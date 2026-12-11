package contracts

import (
	"encoding/json"
	"encoding/xml"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"jamline/internal/localserver"
)

const (
	siteOrigin    = "https://bout.day"
	homepageTitle = "bout.day: free roller derby scoreboard and NSO tools"
)

// seoSite serves the repo's real web sources (homepage, app shell, public files) through the same SPA routing CloudFront applies.
func seoSite(t *testing.T) *httptest.Server {
	t.Helper()
	site := fstest.MapFS{}
	for name, src := range map[string]string{
		"index.html":  "../../web/index.html",
		"app.html":    "../../web/app.html",
		"robots.txt":  "../../web/public/robots.txt",
		"sitemap.xml": "../../web/public/sitemap.xml",
	} {
		raw, err := os.ReadFile(src)
		must(t, err)
		site[name] = &fstest.MapFile{Data: raw}
	}
	srv := httptest.NewServer(localserver.SPAHandler(site))
	t.Cleanup(srv.Close)
	return srv
}

func fetchPage(t *testing.T, srv *httptest.Server, path string) (*http.Response, string) {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	must(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	must(t, err)
	return res, string(body)
}

var jsonLDRe = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)

// Story: a crawler that never runs JavaScript fetches "/" and reads the title, description, canonical, social tags, an h1
// with the intro, the feature list, and a free WebApplication JSON-LD block; "/" is not marked noindex.
func TestHomepageIsCrawlableWithoutJavaScript(t *testing.T) {
	res, page := fetchPage(t, seoSite(t), "/")
	if res.StatusCode != http.StatusOK || res.Header.Get("X-Robots-Tag") != "" || strings.Contains(page, `name="robots"`) {
		t.Fatalf("homepage must be 200 and indexable, got %d robots header %q", res.StatusCode, res.Header.Get("X-Robots-Tag"))
	}
	for _, want := range []string{
		"<title>" + homepageTitle + "</title>",
		`<meta name="description" content="Free flat track roller derby scoreboard and NSO tools`,
		`<link rel="canonical" href="` + siteOrigin + `/" />`,
		`<meta property="og:title" content="` + homepageTitle + `" />`,
		`<meta property="og:url" content="` + siteOrigin + `/" />`,
		`<meta property="og:image" content="` + siteOrigin + `/og.png" />`,
		`<meta property="og:image:width" content="1200" />`,
		`<meta property="og:image:height" content="630" />`,
		`<meta property="og:image:alt" content="bout.day logo with the text: Free flat track roller derby scoreboard" />`,
		`<meta name="twitter:card" content="summary_large_image" />`,
		`<meta name="twitter:image" content="` + siteOrigin + `/og.png" />`,
		`<meta name="twitter:title" content="` + homepageTitle + `" />`,
		`<h1><span>bout`,
		`Free roller derby scoreboard</span></h1>`,
		`A free flat track roller derby scoreboard and NSO tools`,
		`<li><strong>Live scoreboard</strong>`,
		`<li><strong>NSO crew stations</strong>`,
	} {
		if !strings.Contains(page, want) {
			t.Fatalf("homepage HTML lacks %q", want)
		}
	}
	if strings.Count(page, "<h1>") != 1 || !strings.Contains(page, `<div id="app"><main class="page landing">`) {
		t.Fatal("homepage needs exactly one h1 inside the mount element so Preact replaces it in place")
	}

	block := jsonLDRe.FindStringSubmatch(page)
	if block == nil {
		t.Fatal("homepage lacks a JSON-LD block")
	}
	var ld struct {
		Context string `json:"@context"`
		Type    string `json:"@type"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		Free    bool   `json:"isAccessibleForFree"`
		Offers  struct {
			Type  string `json:"@type"`
			Price string `json:"price"`
		} `json:"offers"`
	}
	must(t, json.Unmarshal([]byte(block[1]), &ld))
	if ld.Context != "https://schema.org" || ld.Type != "WebApplication" || ld.Name != "bout.day" || ld.URL != siteOrigin+"/" ||
		!ld.Free || ld.Offers.Type != "Offer" || ld.Offers.Price != "0" {
		t.Fatalf("JSON-LD must describe a free WebApplication at %s, got %+v", siteOrigin, ld)
	}
}

// Story: live bouts, volunteer stations, the console, the dashboard, and auth pages are short-lived or private, so every
// route other than "/" is served the app shell with noindex in both the header and the HTML (no canonical, no homepage copy)
// and stays crawlable so Google can see the directive.
func TestPrivateRoutesAreServedNoindex(t *testing.T) {
	srv := seoSite(t)
	for _, path := range []string{
		"/b/K7Q2MD", "/b/K7Q2MD?mode=arena", "/b/K7Q2MD/nso/join", "/b/K7Q2MD/nso/sbo", "/b/K7Q2MD/nso/hnso",
		"/b/K7Q2MD/coach/join", "/dashboard", "/profile", "/login", "/no-such-page",
	} {
		res, page := fetchPage(t, srv, path)
		if res.StatusCode != http.StatusOK || res.Header.Get("X-Robots-Tag") != "noindex" {
			t.Fatalf("%s: want 200 with X-Robots-Tag noindex, got %d %q", path, res.StatusCode, res.Header.Get("X-Robots-Tag"))
		}
		if !strings.Contains(page, `<meta name="robots" content="noindex" />`) ||
			strings.Contains(page, "rel=\"canonical\"") || strings.Contains(page, "<h1>") || strings.Contains(page, "application/ld+json") {
			t.Fatalf("%s: shell must carry noindex and none of the homepage's SEO markup", path)
		}
	}

	robots := fetchBody(t, srv, "/robots.txt")
	if strings.Contains(strings.ToLower(robots), "disallow: /") {
		t.Fatalf("robots.txt must not block routes Google needs to crawl to see noindex:\n%s", robots)
	}
}

func fetchBody(t *testing.T, srv *httptest.Server, path string) string {
	t.Helper()
	res, body := fetchPage(t, srv, path)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s: want 200, got %d", path, res.StatusCode)
	}
	return body
}

// Story: crawlers read robots.txt (allow everything, point at the sitemap) and sitemap.xml (only the homepage), both served
// as real files rather than the SPA shell.
func TestRobotsAndSitemapAreServed(t *testing.T) {
	srv := seoSite(t)
	res, robots := fetchPage(t, srv, "/robots.txt")
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") ||
		!strings.Contains(robots, "User-agent: *") || !strings.Contains(robots, "Allow: /\n") ||
		!strings.Contains(robots, "Sitemap: "+siteOrigin+"/sitemap.xml") {
		t.Fatalf("robots.txt: %d %q\n%s", res.StatusCode, res.Header.Get("Content-Type"), robots)
	}

	res, sitemap := fetchPage(t, srv, "/sitemap.xml")
	if res.StatusCode != http.StatusOK || !strings.Contains(res.Header.Get("Content-Type"), "xml") || res.Header.Get("X-Robots-Tag") != "" {
		t.Fatalf("sitemap.xml: %d %q robots %q", res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("X-Robots-Tag"))
	}
	var urls struct {
		URL []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	must(t, xml.Unmarshal([]byte(sitemap), &urls))
	if len(urls.URL) != 1 || urls.URL[0].Loc != siteOrigin+"/" {
		t.Fatalf("sitemap must list only the homepage, got %+v", urls.URL)
	}
}

// Story: production serves the same routing from CloudFront, so its rewrite function must send only "/" to the homepage,
// everything else to the noindex shell, and let sitemap.xml through as a static file.
func TestCloudFrontRewriteMatchesLocalShellRouting(t *testing.T) {
	raw, err := os.ReadFile("../../infra/cloudfront.tf")
	must(t, err)
	tf := string(raw)
	for _, want := range []string{
		`request.uri = uri === '/' || uri === '/index.html' ? '/index.html' : '/app.html';`,
		"webmanifest|xml)$/i",
	} {
		if !strings.Contains(tf, want) {
			t.Fatalf("infra/cloudfront.tf rewrite lacks %q", want)
		}
	}
}

// Story: social platforms fetch the share image as a static PNG, so the built bundle ships web/public/og.png at exactly
// 1200x630 and the CloudFront rewrite passes .png files through instead of serving the app shell.
func TestShareImageIsServedAsAPNG(t *testing.T) {
	f, err := os.Open("../../web/public/og.png")
	must(t, err)
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	must(t, err)
	if cfg.Width != 1200 || cfg.Height != 630 {
		t.Fatalf("og.png must be 1200x630, got %dx%d", cfg.Width, cfg.Height)
	}
	info, err := f.Stat()
	must(t, err)
	if info.Size() > 300<<10 {
		t.Fatalf("og.png should stay under 300 KiB, got %d bytes", info.Size())
	}

	raw, err := os.ReadFile("../../infra/cloudfront.tf")
	must(t, err)
	static := regexp.MustCompile(`if \(/\\/\[\^\\/\]\+\\\.\(([^)]*)\)\$/i\.test\(uri\)\)`).FindSubmatch(raw)
	if static == nil || !slices.Contains(strings.Split(string(static[1]), "|"), "png") {
		t.Fatalf("CloudFront rewrite must pass .png files through, got %q", static)
	}

	site := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}, "og.png": {Data: []byte("png")}}
	srv := httptest.NewServer(localserver.SPAHandler(site))
	defer srv.Close()
	res, err := http.Get(srv.URL + "/og.png")
	must(t, err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || res.Header.Get("X-Robots-Tag") != "" {
		t.Fatalf("/og.png: %d %q robots %q", res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("X-Robots-Tag"))
	}
}
