package contracts

import (
	"encoding/json"
	"encoding/xml"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

// Story: crawlers read robots.txt (allow everything, point at the homepage sitemap and the separately published Help
// Center sitemap) and sitemap.xml (only the homepage), both served
// as real files rather than the SPA shell.
func TestRobotsAndSitemapAreServed(t *testing.T) {
	srv := seoSite(t)
	res, robots := fetchPage(t, srv, "/robots.txt")
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/plain") ||
		!strings.Contains(robots, "User-agent: *") || !strings.Contains(robots, "Allow: /\n") ||
		!strings.Contains(robots, "Sitemap: "+siteOrigin+"/sitemap.xml\n") ||
		!strings.Contains(robots, "Sitemap: "+siteOrigin+"/docs/help/sitemap.xml\n") {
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
		`request.uri = uri === '/' ? '/index.html' : '/app.html';`,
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

func requireNode(t *testing.T) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH; run through mise (mise run test:contracts)")
	}
	return node
}

// cloudFrontRequest runs the deployed viewer-request function from infra/cloudfront.tf under node for one request.
func cloudFrontRequest(t *testing.T, node, host, uri string, query map[string]string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("../../infra/cloudfront.tf")
	must(t, err)
	m := regexp.MustCompile(`(?s)resource "aws_cloudfront_function" "spa_rewrite".*?code\s*=\s*<<-JS\n(.*?)\n\s*JS\n`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("spa_rewrite function code not found in infra/cloudfront.tf")
	}
	qs := map[string]map[string]string{}
	for k, v := range query {
		qs[k] = map[string]string{"value": v}
	}
	event, _ := json.Marshal(map[string]any{"request": map[string]any{
		"uri": uri, "querystring": qs, "headers": map[string]any{"host": map[string]string{"value": host}},
	}})
	script := string(m[1]) + "\nprocess.stdout.write(JSON.stringify(handler(" + string(event) + ")));\n"
	out, err := exec.Command(node, "-e", script).Output()
	must(t, err)
	var res map[string]any
	must(t, json.Unmarshal(out, &res))
	return res
}

func redirectLocation(res map[string]any) string {
	if res["statusCode"] != float64(http.StatusMovedPermanently) {
		return ""
	}
	loc, _ := res["headers"].(map[string]any)["location"].(map[string]any)["value"].(string)
	return loc
}

// Story: crawlers see one URL per page. CloudFront 301s /index.html to / (keeping the query), www to the apex, and
// /docs/help to /docs/help/, while "/" itself serves the homepage and app routes get the noindex shell.
func TestCloudFrontCanonicalRedirects(t *testing.T) {
	node := requireNode(t)
	for _, tc := range []struct {
		host, uri string
		query     map[string]string
		location  string
		rewrite   string
	}{
		{host: "bout.day", uri: "/index.html", location: "/"},
		{host: "bout.day", uri: "/index.html", query: map[string]string{"utm_source": "flyer"}, location: "/?utm_source=flyer"},
		{host: "www.bout.day", uri: "/index.html", location: "https://bout.day/index.html"},
		{host: "bout.day", uri: "/docs/help", location: "/docs/help/"},
		{host: "bout.day", uri: "/", rewrite: "/index.html"},
		{host: "bout.day", uri: "/nso/pt", rewrite: "/app.html"},
		{host: "bout.day", uri: "/docs/help/", rewrite: "/docs/help/index.html"},
		{host: "bout.day", uri: "/docs/help/sitemap.xml", rewrite: "/docs/help/sitemap.xml"},
	} {
		res := cloudFrontRequest(t, node, tc.host, tc.uri, tc.query)
		if tc.location != "" {
			if redirectLocation(res) != tc.location {
				t.Fatalf("%s%s: want 301 %s, got %v", tc.host, tc.uri, tc.location, res)
			}
			continue
		}
		if _, isRedirect := res["statusCode"]; isRedirect || res["uri"] != tc.rewrite {
			t.Fatalf("%s%s: want origin uri %s, got %v", tc.host, tc.uri, tc.rewrite, res)
		}
	}
}

// Story: local and offline servers match production: /index.html redirects to the homepage instead of serving a
// duplicate copy of it.
func TestLocalIndexHTMLRedirectsToTheHomepage(t *testing.T) {
	srv := seoSite(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(srv.URL + "/index.html")
	must(t, err)
	res.Body.Close()
	loc, err := res.Location()
	must(t, err)
	if res.StatusCode != http.StatusMovedPermanently || loc.Path != "/" {
		t.Fatalf("/index.html: %d %v", res.StatusCode, loc)
	}
}

// Story: every generated Help Center page names its own canonical bout.day URL (the hub as /docs/help/), and the Help
// Center sitemap that robots.txt advertises lists exactly those pages.
func TestHelpCenterPagesAreCanonicalAndListedInTheirSitemap(t *testing.T) {
	node := requireNode(t)
	dir := t.TempDir()
	lib, err := filepath.Abs("../../scripts/vignettes/lib/help-center.mjs")
	must(t, err)
	script := `import { writeHelpCenter } from ` + strconv.Quote("file://"+lib) + `;
writeHelpCenter(process.argv[1], [{ slug: 'setup', title: 'Setup', shortTitle: 'Setup', steps: [{ title: 'One', roles: ['hnso'], shots: [] }] }], []);`
	if out, err := exec.Command(node, "--input-type=module", "-e", script, dir).CombinedOutput(); err != nil {
		t.Fatalf("generate Help Center: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "sitemap.xml"))
	must(t, err)
	var sm struct {
		URL []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	must(t, xml.Unmarshal(raw, &sm))
	var listed []string
	for _, u := range sm.URL {
		listed = append(listed, u.Loc)
	}
	pages, err := filepath.Glob(filepath.Join(dir, "*.html"))
	must(t, err)
	canonicalRe := regexp.MustCompile(`<link rel="canonical" href="([^"]+)" />`)
	var canonicals []string
	for _, p := range pages {
		html, err := os.ReadFile(p)
		must(t, err)
		m := canonicalRe.FindAllSubmatch(html, -1)
		want := siteOrigin + "/docs/help/" + filepath.Base(p)
		if filepath.Base(p) == "index.html" {
			want = siteOrigin + "/docs/help/"
		}
		if len(m) != 1 || string(m[0][1]) != want {
			t.Fatalf("%s: want one canonical %s, got %q", filepath.Base(p), want, m)
		}
		canonicals = append(canonicals, want)
	}
	slices.Sort(listed)
	slices.Sort(canonicals)
	if len(pages) < 3 || !slices.Equal(listed, canonicals) {
		t.Fatalf("sitemap must list exactly the generated pages:\nsitemap %v\npages   %v", listed, canonicals)
	}
}

// Story: CloudFront 301s /index.html to /, and a Service Worker may not answer a navigation with a redirected response,
// so the offline shell caches and serves the homepage as "/" and never touches /index.html.
func TestServiceWorkerNeverCachesOrServesIndexHTML(t *testing.T) {
	raw, err := os.ReadFile("../../web/public/sw.js")
	must(t, err)
	sw := string(raw)
	if strings.Contains(sw, "'/index.html'") || strings.Contains(sw, `"/index.html"`) {
		t.Fatal("sw.js must not precache or serve /index.html; CloudFront redirects it to /")
	}
	precache := regexp.MustCompile(`const PRECACHE = \[([^\]]*)\]`).FindStringSubmatch(sw)
	if precache == nil || !strings.Contains(precache[1], "'/'") || !strings.Contains(precache[1], "'/app.html'") {
		t.Fatalf("sw.js must precache / and /app.html, got %q", precache)
	}
	if !strings.Contains(sw, "caches.match(url.pathname === '/' ? '/' : '/app.html')") {
		t.Fatal("offline navigation must fall back to the cached / for the homepage and /app.html elsewhere")
	}
	if !regexp.MustCompile(`const CACHE = 'jamline-shell-v([4-9]|\d{2,})'`).MatchString(sw) {
		t.Fatal("bump the shell cache name so installed clients drop the cache that held /index.html")
	}
}
