package appstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
	"github.com/yazawa/isotty/internal/isotty/host/redact"
	"github.com/yazawa/isotty/internal/isotty/host/review"
)

// reviewWait is how long a read waits for the human's review before the VM
// is told to ask for it; the same read again finds the decision.
var reviewWait = review.Life

// Delivery is what the relay handed the VM, or was kept from it, for the
// audit record. Content and Marks are those of an answer the filter read;
// the other reads are recorded by their target alone.
type Delivery struct {
	// Passed is how a read's answer came to be handed to the VM.
	// Withheld: the human kept it from the VM, and the record carries no
	// content.
	review.Passed
	Withheld bool
	Target   string
	Content  string
	Marks    []redact.Mark
}

// released is the state of the version that is on the store.
const released = "READY_FOR_DISTRIBUTION"

// platforms are the platforms as the VM names them and as App Store
// Connect does.
var platforms = map[string]string{"ios": "IOS", "macos": "MAC_OS", "tvos": "TV_OS", "visionos": "VISION_OS"}

// A version or a build number, as part of a request to App Store Connect.
var numberPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Version is a version of an app on the App Store.
type Version struct {
	Platform        string `json:"platform"`
	Version         string `json:"version"`
	State           string `json:"state"`
	ReleaseType     string `json:"release_type,omitempty"`
	Created         string `json:"created,omitempty"`
	EarliestRelease string `json:"earliest_release,omitempty"`
}

// VersionDetail is a version with what the store says of it in each
// language, the build it ships and where its review stands.
type VersionDetail struct {
	Version
	WhatsNew []Localization `json:"whats_new"`
	Build    *Build         `json:"build"`
	Review   *Review        `json:"review"`
}

// Localization is the "What's New in This Version" of one language.
type Localization struct {
	Locale   string `json:"locale"`
	WhatsNew string `json:"whats_new"`
}

// Review is a submission of the version to App Review.
type Review struct {
	State     string `json:"state"`
	Submitted string `json:"submitted,omitempty"`
}

// Build is an uploaded build.
type Build struct {
	Number          string `json:"number"`
	ProcessingState string `json:"processing_state"`
	Uploaded        string `json:"uploaded,omitempty"`
	Expires         string `json:"expires,omitempty"`
	Expired         bool   `json:"expired"`
	Audience        string `json:"audience,omitempty"`
}

// BuildDetail is a build with where it went: TestFlight, and the version
// of the App Store it is attached to.
type BuildDetail struct {
	Platform string `json:"platform"`
	Version  string `json:"version"`
	Build
	TestFlight      *TestFlight `json:"testflight"`
	BetaGroups      []BetaGroup `json:"beta_groups"`
	AppStoreVersion *Version    `json:"app_store_version"`
}

// TestFlight is where a build stands for the testers.
type TestFlight struct {
	Internal   string  `json:"internal"`
	External   string  `json:"external"`
	BetaReview *Review `json:"beta_review"`
}

// BetaGroup is a group of testers the build was added to. The testers are
// people and are not read.
type BetaGroup struct {
	Name     string `json:"name"`
	Internal bool   `json:"internal"`
}

type relay struct {
	pins    ProjectConfig
	api     *API
	reviews *review.Queue
	filter  *redact.Filter
	record  func(Delivery) error

	mu  sync.Mutex
	ids map[string]string
}

// Handler serves the VM's reads of the apps pinned for the project. Each
// read that reached App Store Connect and was answered is recorded. What
// was told App Review is someone's words, so it goes through the filter
// and the human's review as a mail or an issue does.
func Handler(pins ProjectConfig, api *API, gitleaksConfig string, reviews *review.Queue, record func(Delivery) error) (http.Handler, error) {
	filter, err := redact.NewFilter(gitleaksConfig)
	if err != nil {
		return nil, err
	}
	r := &relay{pins: pins, api: api, reviews: reviews, filter: filter, record: record, ids: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("GET /{app}/versions", r.read(r.versions))
	mux.HandleFunc("GET /{app}/version", r.read(r.version))
	mux.HandleFunc("GET /{app}/build", r.read(r.build))
	mux.HandleFunc("GET /{app}/reviews", r.read(r.submissions))
	mux.HandleFunc("GET /{app}/review-notes", r.reviewNotes)
	return mux, nil
}

func (r *relay) status(w http.ResponseWriter, _ *http.Request) {
	type named struct {
		Bundle string `json:"bundle"`
		Review bool   `json:"review"`
	}
	apps := make([]named, len(r.pins.Apps))
	for i, bundle := range r.pins.Apps {
		apps[i] = named{Bundle: bundle, Review: !r.pins.Approves(bundle)}
	}
	gateway.WriteJSON(w, http.StatusOK, map[string]any{"apps": apps})
}

// pinned tells whether the app is named for the VM, and answers when not.
func (r *relay) pinned(w http.ResponseWriter, bundle string) bool {
	if r.pins.Has(bundle) {
		return true
	}
	gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("%s is not among the apps named for this VM; ask the human to run `isotty host appstore add %s` on the host if it should be", bundle, bundle))
	return false
}

// fail answers with why a read was not made.
func fail(w http.ResponseWriter, err error) {
	var refused refusal
	if errors.As(err, &refused) {
		gateway.WriteError(w, refused.status, refused.message)
		return
	}
	gateway.WriteError(w, http.StatusBadGateway, err.Error())
}

// refusal is a request the relay does not send on, with the status the VM
// is told.
type refusal struct {
	status  int
	message string
}

func (e refusal) Error() string { return e.message }

func refuse(status int, format string, args ...any) error {
	return refusal{status: status, message: fmt.Sprintf(format, args...)}
}

// read answers one of the reads of an app: the app must be pinned, and
// what it needs of the request is checked before anything is asked of App
// Store Connect.
func (r *relay) read(answer func(ctx context.Context, bundle string, req *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		bundle := req.PathValue("app")
		if !r.pinned(w, bundle) {
			return
		}
		result, err := answer(req.Context(), bundle, req)
		if err != nil {
			fail(w, err)
			return
		}
		if err := r.record(Delivery{Target: req.URL.RequestURI()}); err != nil {
			gateway.WriteError(w, http.StatusInternalServerError, "the read was not recorded, so it is not handed over: "+err.Error())
			return
		}
		gateway.WriteJSON(w, http.StatusOK, result)
	}
}

// appID finds the app by its bundle id, once for the life of the relay.
func (r *relay) appID(ctx context.Context, bundle string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if id, ok := r.ids[bundle]; ok {
		return id, nil
	}
	id, err := FindApp(ctx, r.api, bundle)
	if err != nil {
		return "", err
	}
	r.ids[bundle] = id
	return id, nil
}

// CountApps asks App Store Connect for the apps the key sees, which tells
// that it takes the key, and returns how many came on the first page.
func CountApps(ctx context.Context, api *API) (int, error) {
	apps, _, err := api.page(ctx, "/v1/apps", param{"fields[apps]", "bundleId"}, param{"limit", "200"})
	return len(apps), err
}

// FindApp returns the id App Store Connect knows the app by. The key must
// see the app: an individual key sees the apps of its user.
func FindApp(ctx context.Context, api *API, bundle string) (string, error) {
	apps, _, err := api.list(ctx, "/v1/apps", param{"filter[bundleId]", bundle}, param{"fields[apps]", "bundleId"}, param{"limit", "200"})
	if err != nil {
		return "", err
	}
	// App Store Connect does not say that the filter matches the whole
	// bundle id, so the answer is compared.
	for _, app := range apps {
		var attrs struct {
			BundleID string `json:"bundleId"`
		}
		if err := json.Unmarshal(app.Attributes, &attrs); err != nil {
			return "", fmt.Errorf("parse App Store Connect's app: %w", err)
		}
		if attrs.BundleID == bundle {
			return app.ID, nil
		}
	}
	return "", refuse(http.StatusNotFound, "App Store Connect shows no app with the bundle id %s to the key on the host", bundle)
}

func platformOf(req *http.Request, required bool) (string, error) {
	name := req.URL.Query().Get("platform")
	if name == "" && !required {
		return "", nil
	}
	platform, ok := platforms[name]
	if !ok {
		return "", refuse(http.StatusBadRequest, "platform must be ios, macos, tvos or visionos, not %q", name)
	}
	return platform, nil
}

func numberOf(req *http.Request, name string) (string, error) {
	value := req.URL.Query().Get(name)
	if !numberPattern.MatchString(value) {
		return "", refuse(http.StatusBadRequest, "%s must be letters, digits, ., - and _, not %q", name, value)
	}
	return value, nil
}

const versionFields = "platform,versionString,appVersionState,releaseType,createdDate,earliestReleaseDate"

func versionOf(item resource) (Version, error) {
	var attrs struct {
		Platform            string `json:"platform"`
		VersionString       string `json:"versionString"`
		AppVersionState     string `json:"appVersionState"`
		ReleaseType         string `json:"releaseType"`
		CreatedDate         string `json:"createdDate"`
		EarliestReleaseDate string `json:"earliestReleaseDate"`
	}
	if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
		return Version{}, fmt.Errorf("parse App Store Connect's version: %w", err)
	}
	return Version{Platform: platformName(attrs.Platform), Version: attrs.VersionString, State: attrs.AppVersionState,
		ReleaseType: attrs.ReleaseType, Created: attrs.CreatedDate, EarliestRelease: attrs.EarliestReleaseDate}, nil
}

// platformName is the platform as the VM names it.
func platformName(platform string) string {
	for name, upstream := range platforms {
		if upstream == platform {
			return name
		}
	}
	return platform
}

// listVersions returns the versions of the app, the newest first, with
// the object of each.
func (r *relay) listVersions(ctx context.Context, app string, filters ...param) ([]Version, []resource, error) {
	params := append(filters, param{"fields[appStoreVersions]", versionFields}, param{"limit", "200"})
	items, _, err := r.api.list(ctx, "/v1/apps/"+app+"/appStoreVersions", params...)
	if err != nil {
		return nil, nil, err
	}
	type pair struct {
		version Version
		item    resource
	}
	pairs := make([]pair, len(items))
	for i, item := range items {
		version, err := versionOf(item)
		if err != nil {
			return nil, nil, err
		}
		pairs[i] = pair{version, item}
	}
	// App Store Connect offers no order for this list.
	slices.SortStableFunc(pairs, func(a, b pair) int { return strings.Compare(b.version.Created, a.version.Created) })
	versions := make([]Version, len(pairs))
	for i, p := range pairs {
		versions[i], items[i] = p.version, p.item
	}
	return versions, items, nil
}

// namedVersion returns the version of the number among those App Store
// Connect answered, with its object. App Store Connect does not say that
// its filter matches the whole version, so the answer is compared.
func namedVersion(versions []Version, items []resource, number string) (Version, resource, bool) {
	for i, v := range versions {
		if v.Version == number {
			return v, items[i], true
		}
	}
	return Version{}, resource{}, false
}

func (r *relay) versions(ctx context.Context, bundle string, req *http.Request) (any, error) {
	platform, err := platformOf(req, false)
	if err != nil {
		return nil, err
	}
	app, err := r.appID(ctx, bundle)
	if err != nil {
		return nil, err
	}
	var filters []param
	if platform != "" {
		filters = append(filters, param{"filter[platform]", platform})
	}
	versions, _, err := r.listVersions(ctx, app, filters...)
	if err != nil {
		return nil, err
	}
	return map[string]any{"versions": versions}, nil
}

// version answers the named version, or with no name the one that is on
// the store now.
func (r *relay) version(ctx context.Context, bundle string, req *http.Request) (any, error) {
	platform, err := platformOf(req, true)
	if err != nil {
		return nil, err
	}
	filters := []param{{"filter[platform]", platform}}
	named := req.URL.Query().Has("version")
	var number string
	if named {
		if number, err = numberOf(req, "version"); err != nil {
			return nil, err
		}
		filters = append(filters, param{"filter[versionString]", number})
	} else {
		filters = append(filters, param{"filter[appVersionState]", released})
	}
	app, err := r.appID(ctx, bundle)
	if err != nil {
		return nil, err
	}
	versions, items, err := r.listVersions(ctx, app, filters...)
	if err != nil {
		return nil, err
	}
	if named {
		found, item, ok := namedVersion(versions, items, number)
		if !ok {
			return nil, refuse(http.StatusNotFound, "App Store Connect has no such version of the app for %s", platformName(platform))
		}
		versions, items = []Version{found}, []resource{item}
	}
	if len(versions) == 0 {
		return nil, refuse(http.StatusNotFound, "no version of the app is on the store for %s", platformName(platform))
	}
	detail := VersionDetail{Version: versions[0], WhatsNew: []Localization{}}
	id := items[0].ID

	localizations, _, err := r.api.list(ctx, "/v1/appStoreVersions/"+id+"/appStoreVersionLocalizations",
		param{"fields[appStoreVersionLocalizations]", "locale,whatsNew"}, param{"limit", "200"})
	if err != nil {
		return nil, err
	}
	for _, item := range localizations {
		var attrs struct {
			Locale   string `json:"locale"`
			WhatsNew string `json:"whatsNew"`
		}
		if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's localization: %w", err)
		}
		detail.WhatsNew = append(detail.WhatsNew, Localization{Locale: attrs.Locale, WhatsNew: attrs.WhatsNew})
	}
	slices.SortFunc(detail.WhatsNew, func(a, b Localization) int { return strings.Compare(a.Locale, b.Locale) })

	attached, _, err := r.api.one(ctx, "/v1/appStoreVersions/"+id+"/build", param{"fields[builds]", buildFields})
	if err != nil {
		return nil, err
	}
	if attached != nil {
		build, err := buildOf(*attached)
		if err != nil {
			return nil, err
		}
		detail.Build = &build
	}

	// The submissions of the app name the version they are for; the last
	// one of this version is where its review stands. App Store Connect
	// names the version of a submission only when it is asked to include
	// it.
	submissions, _, err := r.api.list(ctx, "/v1/reviewSubmissions", param{"filter[app]", app}, param{"filter[platform]", platform},
		param{"include", "appStoreVersionForReview"},
		param{"fields[reviewSubmissions]", "state,submittedDate,appStoreVersionForReview"},
		param{"fields[appStoreVersions]", "versionString"}, param{"limit", "200"})
	if err != nil {
		return nil, err
	}
	for _, item := range submissions {
		if !slices.Contains(item.Relationships["appStoreVersionForReview"].ids(), id) {
			continue
		}
		var attrs struct {
			State         string `json:"state"`
			SubmittedDate string `json:"submittedDate"`
		}
		if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's review submission: %w", err)
		}
		if detail.Review == nil || attrs.SubmittedDate >= detail.Review.Submitted {
			detail.Review = &Review{State: attrs.State, Submitted: attrs.SubmittedDate}
		}
	}
	return detail, nil
}

const buildFields = "version,processingState,uploadedDate,expirationDate,expired,buildAudienceType"

func buildOf(item resource) (Build, error) {
	var attrs struct {
		Version           string `json:"version"`
		ProcessingState   string `json:"processingState"`
		UploadedDate      string `json:"uploadedDate"`
		ExpirationDate    string `json:"expirationDate"`
		Expired           bool   `json:"expired"`
		BuildAudienceType string `json:"buildAudienceType"`
	}
	if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
		return Build{}, fmt.Errorf("parse App Store Connect's build: %w", err)
	}
	return Build{Number: attrs.Version, ProcessingState: attrs.ProcessingState, Uploaded: attrs.UploadedDate,
		Expires: attrs.ExpirationDate, Expired: attrs.Expired, Audience: attrs.BuildAudienceType}, nil
}

// build answers the build of the version with the build number.
func (r *relay) build(ctx context.Context, bundle string, req *http.Request) (any, error) {
	platform, err := platformOf(req, true)
	if err != nil {
		return nil, err
	}
	version, err := numberOf(req, "version")
	if err != nil {
		return nil, err
	}
	number, err := numberOf(req, "build")
	if err != nil {
		return nil, err
	}
	app, err := r.appID(ctx, bundle)
	if err != nil {
		return nil, err
	}
	builds, included, err := r.api.list(ctx, "/v1/builds",
		param{"filter[app]", app}, param{"filter[preReleaseVersion.version]", version}, param{"filter[version]", number},
		param{"filter[preReleaseVersion.platform]", platform},
		param{"include", "buildBetaDetail,betaAppReviewSubmission,betaGroups,appStoreVersion"},
		param{"fields[builds]", buildFields + ",buildBetaDetail,betaAppReviewSubmission,betaGroups,appStoreVersion"},
		param{"fields[buildBetaDetails]", "internalBuildState,externalBuildState"},
		param{"fields[betaAppReviewSubmissions]", "betaReviewState,submittedDate"},
		param{"fields[betaGroups]", "name,isInternalGroup"},
		param{"fields[appStoreVersions]", versionFields},
		param{"limit", "200"}, param{"limit[betaGroups]", "50"})
	if err != nil {
		return nil, err
	}
	if len(builds) == 0 {
		return nil, refuse(http.StatusNotFound, "App Store Connect has no build %s of version %s of the app for %s", number, version, platformName(platform))
	}
	item := builds[0]
	build, err := buildOf(item)
	if err != nil {
		return nil, err
	}
	detail := BuildDetail{Platform: platformName(platform), Version: version, Build: build, BetaGroups: []BetaGroup{}}
	related := func(name, kind string) []resource {
		ids := item.Relationships[name].ids()
		return slices.DeleteFunc(slices.Clone(included), func(other resource) bool {
			return other.Type != kind || !slices.Contains(ids, other.ID)
		})
	}
	for _, beta := range related("buildBetaDetail", "buildBetaDetails") {
		var attrs struct {
			InternalBuildState string `json:"internalBuildState"`
			ExternalBuildState string `json:"externalBuildState"`
		}
		if err := json.Unmarshal(beta.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's beta detail: %w", err)
		}
		detail.TestFlight = &TestFlight{Internal: attrs.InternalBuildState, External: attrs.ExternalBuildState}
	}
	for _, review := range related("betaAppReviewSubmission", "betaAppReviewSubmissions") {
		var attrs struct {
			BetaReviewState string `json:"betaReviewState"`
			SubmittedDate   string `json:"submittedDate"`
		}
		if err := json.Unmarshal(review.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's beta review: %w", err)
		}
		if detail.TestFlight == nil {
			detail.TestFlight = &TestFlight{}
		}
		detail.TestFlight.BetaReview = &Review{State: attrs.BetaReviewState, Submitted: attrs.SubmittedDate}
	}
	for _, group := range related("betaGroups", "betaGroups") {
		var attrs struct {
			Name            string `json:"name"`
			IsInternalGroup bool   `json:"isInternalGroup"`
		}
		if err := json.Unmarshal(group.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's beta group: %w", err)
		}
		detail.BetaGroups = append(detail.BetaGroups, BetaGroup{Name: attrs.Name, Internal: attrs.IsInternalGroup})
	}
	slices.SortFunc(detail.BetaGroups, func(a, b BetaGroup) int { return strings.Compare(a.Name, b.Name) })
	for _, attached := range related("appStoreVersion", "appStoreVersions") {
		version, err := versionOf(attached)
		if err != nil {
			return nil, err
		}
		detail.AppStoreVersion = &version
	}
	return detail, nil
}

// itemKinds are what a submission to App Review can hold, as App Store
// Connect names the relationships of an item. The first form of a product
// page test, appStoreVersionExperiment, is left out: App Store Connect
// refuses a request that includes both forms, and the second is the one
// in use. An item of a kind not among these is answered as "other".
var itemKinds = []string{"appStoreVersion", "appCustomProductPageVersion", "appStoreVersionExperimentV2",
	"appEvent", "appAssetLibraryImage", "appAssetLibraryVideo", "backgroundAssetVersion", "gameCenterAchievementVersion",
	"gameCenterActivityVersion", "gameCenterChallengeVersion", "gameCenterLeaderboardSetVersion", "gameCenterLeaderboardVersion",
	"inAppPurchaseVersion", "subscriptionVersion", "subscriptionGroupVersion", "retentionMessageVersion"}

// Submission is one submission to App Review and what it held. Who made
// it is not read.
type Submission struct {
	Platform  string `json:"platform"`
	State     string `json:"state"`
	Submitted string `json:"submitted,omitempty"`
	// Version is the app version the submission was for, when it was for
	// one.
	Version string           `json:"version,omitempty"`
	Items   []SubmissionItem `json:"items"`
}

// SubmissionItem is one thing a submission held and how it fared.
type SubmissionItem struct {
	// Kind is App Store Connect's name for what the item is.
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Version string `json:"version,omitempty"`
}

func versionString(item resource) (string, error) {
	var attrs struct {
		VersionString string `json:"versionString"`
	}
	if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
		return "", fmt.Errorf("parse App Store Connect's version: %w", err)
	}
	return attrs.VersionString, nil
}

// submissions answers the app's submissions to App Review, the newest
// first, with what each held. Each submission's items are a request of
// their own, so the newest few are answered and the rest counted.
func (r *relay) submissions(ctx context.Context, bundle string, req *http.Request) (any, error) {
	platform, err := platformOf(req, false)
	if err != nil {
		return nil, err
	}
	limit := 20
	if value := req.URL.Query().Get("limit"); value != "" {
		if limit, err = strconv.Atoi(value); err != nil || limit < 1 || limit > 200 {
			return nil, refuse(http.StatusBadRequest, "limit must be a number from 1 to 200, not %q", value)
		}
	}
	app, err := r.appID(ctx, bundle)
	if err != nil {
		return nil, err
	}
	params := []param{{"filter[app]", app}}
	if platform != "" {
		params = append(params, param{"filter[platform]", platform})
	}
	params = append(params, param{"include", "appStoreVersionForReview"},
		param{"fields[reviewSubmissions]", "platform,state,submittedDate,appStoreVersionForReview"},
		param{"fields[appStoreVersions]", "versionString"}, param{"limit", "200"})
	found, included, err := r.api.list(ctx, "/v1/reviewSubmissions", params...)
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	for _, other := range included {
		if other.Type == "appStoreVersions" {
			if versions[other.ID], err = versionString(other); err != nil {
				return nil, err
			}
		}
	}
	type entry struct {
		id string
		Submission
	}
	entries := make([]entry, len(found))
	for i, item := range found {
		var attrs struct {
			Platform      string `json:"platform"`
			State         string `json:"state"`
			SubmittedDate string `json:"submittedDate"`
		}
		if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
			return nil, fmt.Errorf("parse App Store Connect's review submission: %w", err)
		}
		entries[i] = entry{id: item.ID, Submission: Submission{Platform: platformName(attrs.Platform), State: attrs.State, Submitted: attrs.SubmittedDate, Items: []SubmissionItem{}}}
		for _, id := range item.Relationships["appStoreVersionForReview"].ids() {
			entries[i].Version = versions[id]
		}
	}
	// One not yet submitted has no date, and comes first.
	slices.SortStableFunc(entries, func(a, b entry) int {
		if (a.Submitted == "") != (b.Submitted == "") {
			if a.Submitted == "" {
				return -1
			}
			return 1
		}
		return strings.Compare(b.Submitted, a.Submitted)
	})
	total := len(entries)
	entries = entries[:min(limit, total)]
	submissions := make([]Submission, len(entries))
	for i, e := range entries {
		items, included, err := r.api.list(ctx, "/v1/reviewSubmissions/"+e.id+"/items",
			param{"include", strings.Join(itemKinds, ",")}, param{"fields[appStoreVersions]", "versionString"}, param{"limit", "200"})
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			var attrs struct {
				State string `json:"state"`
			}
			if err := json.Unmarshal(item.Attributes, &attrs); err != nil {
				return nil, fmt.Errorf("parse App Store Connect's review submission item: %w", err)
			}
			held := SubmissionItem{Kind: "other", State: attrs.State}
			for _, kind := range itemKinds {
				ids := item.Relationships[kind].ids()
				if len(ids) == 0 {
					continue
				}
				held.Kind = kind
				for _, other := range included {
					if kind == "appStoreVersion" && other.Type == "appStoreVersions" && other.ID == ids[0] {
						if held.Version, err = versionString(other); err != nil {
							return nil, err
						}
					}
				}
			}
			e.Items = append(e.Items, held)
		}
		submissions[i] = e.Submission
	}
	return map[string]any{"submissions": submissions, "total": total}, nil
}

// ReviewNotes is what the human told App Review for a version. Who to
// call and how to sign in are a person's and a secret, and are told only
// as being there or not.
type ReviewNotes struct {
	Platform            string       `json:"platform"`
	Version             string       `json:"version"`
	State               string       `json:"state"`
	Notes               string       `json:"notes"`
	DemoAccountRequired bool         `json:"demo_account_required"`
	DemoAccountSet      bool         `json:"demo_account_set"`
	ContactSet          bool         `json:"contact_set"`
	Attachments         []Attachment `json:"attachments"`
}

// Attachment is a file sent to App Review with a version; its content is
// not read.
type Attachment struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// reviewNotes answers what was told App Review for the version: the notes
// and the names of the attachments through the filter, and the answer
// through the human's review unless they approved the app in advance.
// The demo account's password is not asked of App Store Connect at all.
func (r *relay) reviewNotes(w http.ResponseWriter, req *http.Request) {
	bundle := req.PathValue("app")
	if !r.pinned(w, bundle) {
		return
	}
	ctx := req.Context()
	notes, err := r.readReviewNotes(ctx, bundle, req)
	if err != nil {
		fail(w, err)
		return
	}
	target := req.URL.RequestURI()
	r.reviews.Answer(w, req, r.pins.Approves(bundle), reviewWait, func(hidden []string) (review.Rendered, error) {
		filtered := notes
		var marks []redact.Mark
		text, found := r.filter.TextHiding(notes.Notes, hidden)
		for _, m := range found {
			m.Field = "notes"
			marks = append(marks, m)
		}
		filtered.Notes = text
		filtered.Attachments = make([]Attachment, len(notes.Attachments))
		var display strings.Builder
		fmt.Fprintf(&display, "%s %s (%s), what was told App Review\n", notes.Platform, notes.Version, notes.State)
		fmt.Fprintf(&display, "demo account: required %t, set %t; contact set %t\n", notes.DemoAccountRequired, notes.DemoAccountSet, notes.ContactSet)
		for i, a := range notes.Attachments {
			name, found := r.filter.TextHiding(a.Name, hidden)
			for _, m := range found {
				m.Field = fmt.Sprintf("attachments[%d].name", i)
				marks = append(marks, m)
			}
			filtered.Attachments[i] = Attachment{Name: name, Size: a.Size}
			fmt.Fprintf(&display, "attachment: %s (%d bytes)\n", name, a.Size)
		}
		fmt.Fprintf(&display, "\n%s\n", text)
		body, err := json.Marshal(filtered)
		if err != nil {
			return review.Rendered{}, err
		}
		return review.Rendered{ContentType: "application/json", Content: string(body), Marks: marks, Display: display.String()}, nil
	},
		func(rendered review.Rendered, how review.Passed) error {
			return r.record(Delivery{Passed: how, Target: target, Content: rendered.Content, Marks: rendered.Marks})
		},
		func() error { return r.record(Delivery{Withheld: true, Target: target}) })
}

func (r *relay) readReviewNotes(ctx context.Context, bundle string, req *http.Request) (ReviewNotes, error) {
	platform, err := platformOf(req, true)
	if err != nil {
		return ReviewNotes{}, err
	}
	number, err := numberOf(req, "version")
	if err != nil {
		return ReviewNotes{}, err
	}
	app, err := r.appID(ctx, bundle)
	if err != nil {
		return ReviewNotes{}, err
	}
	versions, items, err := r.listVersions(ctx, app, param{"filter[platform]", platform}, param{"filter[versionString]", number})
	if err != nil {
		return ReviewNotes{}, err
	}
	version, item, ok := namedVersion(versions, items, number)
	if !ok {
		return ReviewNotes{}, refuse(http.StatusNotFound, "App Store Connect has no such version of the app for %s", platformName(platform))
	}
	detail, included, err := r.api.one(ctx, "/v1/appStoreVersions/"+item.ID+"/appStoreReviewDetail",
		param{"include", "appStoreReviewAttachments"},
		param{"fields[appStoreReviewDetails]", "contactFirstName,contactLastName,contactPhone,contactEmail,demoAccountName,demoAccountRequired,notes,appStoreReviewAttachments"},
		param{"fields[appStoreReviewAttachments]", "fileName,fileSize"})
	if err != nil {
		return ReviewNotes{}, err
	}
	if detail == nil {
		return ReviewNotes{}, refuse(http.StatusNotFound, "App Store Connect has nothing that was told App Review for version %s of the app for %s", number, platformName(platform))
	}
	var attrs struct {
		ContactFirstName    string `json:"contactFirstName"`
		ContactLastName     string `json:"contactLastName"`
		ContactPhone        string `json:"contactPhone"`
		ContactEmail        string `json:"contactEmail"`
		DemoAccountName     string `json:"demoAccountName"`
		DemoAccountRequired bool   `json:"demoAccountRequired"`
		Notes               string `json:"notes"`
	}
	if err := json.Unmarshal(detail.Attributes, &attrs); err != nil {
		return ReviewNotes{}, fmt.Errorf("parse App Store Connect's review detail: %w", err)
	}
	notes := ReviewNotes{Platform: version.Platform, Version: version.Version, State: version.State, Notes: attrs.Notes,
		DemoAccountRequired: attrs.DemoAccountRequired, DemoAccountSet: attrs.DemoAccountName != "",
		ContactSet:  attrs.ContactFirstName+attrs.ContactLastName+attrs.ContactPhone+attrs.ContactEmail != "",
		Attachments: []Attachment{}}
	ids := detail.Relationships["appStoreReviewAttachments"].ids()
	for _, other := range included {
		if other.Type != "appStoreReviewAttachments" || !slices.Contains(ids, other.ID) {
			continue
		}
		var file struct {
			FileName string `json:"fileName"`
			FileSize int64  `json:"fileSize"`
		}
		if err := json.Unmarshal(other.Attributes, &file); err != nil {
			return ReviewNotes{}, fmt.Errorf("parse App Store Connect's review attachment: %w", err)
		}
		notes.Attachments = append(notes.Attachments, Attachment{Name: file.FileName, Size: file.FileSize})
	}
	slices.SortFunc(notes.Attachments, func(a, b Attachment) int { return strings.Compare(a.Name, b.Name) })
	return notes, nil
}
