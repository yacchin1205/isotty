package appstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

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
	pins   ProjectConfig
	api    *API
	record func(target string) error

	mu  sync.Mutex
	ids map[string]string
}

// Handler serves the VM's reads of the apps pinned for the project. Each
// read that reached App Store Connect and was answered is recorded.
func Handler(pins ProjectConfig, api *API, record func(target string) error) http.Handler {
	r := &relay{pins: pins, api: api, record: record, ids: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", r.status)
	mux.HandleFunc("GET /{app}/versions", r.read(r.versions))
	mux.HandleFunc("GET /{app}/version", r.read(r.version))
	mux.HandleFunc("GET /{app}/build", r.read(r.build))
	return mux
}

func (r *relay) status(w http.ResponseWriter, _ *http.Request) {
	gateway.WriteJSON(w, http.StatusOK, map[string]any{"apps": r.pins.Apps})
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
		if !r.pins.Has(bundle) {
			gateway.WriteError(w, http.StatusForbidden, fmt.Sprintf("%s is not among the apps named for this VM; ask the human to run `isotty host appstore add %s` on the host if it should be", bundle, bundle))
			return
		}
		result, err := answer(req.Context(), bundle, req)
		var refused refusal
		var apiErr *APIError
		switch {
		case errors.As(err, &refused):
			gateway.WriteError(w, refused.status, refused.message)
		case errors.As(err, &apiErr):
			gateway.WriteError(w, http.StatusBadGateway, apiErr.Error())
		case err != nil:
			gateway.WriteError(w, http.StatusBadGateway, err.Error())
		default:
			if err := r.record(req.URL.RequestURI()); err != nil {
				gateway.WriteError(w, http.StatusInternalServerError, "the read was not recorded, so it is not handed over: "+err.Error())
				return
			}
			gateway.WriteJSON(w, http.StatusOK, result)
		}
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
	if named {
		number, err := numberOf(req, "version")
		if err != nil {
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
	if len(versions) == 0 {
		if named {
			return nil, refuse(http.StatusNotFound, "App Store Connect has no such version of the app for %s", platformName(platform))
		}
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

	attached, err := r.api.one(ctx, "/v1/appStoreVersions/"+id+"/build", param{"fields[builds]", buildFields})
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
