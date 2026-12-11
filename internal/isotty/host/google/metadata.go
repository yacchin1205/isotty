package google

import (
	"errors"
	"net/http"
	"time"

	"github.com/yazawa/isotty/internal/isotty/host/gateway"
)

// MetadataPath is where the gateway answers as Compute Engine's metadata
// server, for the tools that find their credential only through
// Application Default Credentials, such as the Firebase CLI. `isotty-google
// exec` points them at it with GCE_METADATA_HOST.
const MetadataPath = "/computeMetadata/v1"

// metadataTokenLife is the least a token handed through the metadata
// answers lasts. The Firebase CLI takes a token once and keeps it for the
// whole command, and cannot renew one from Application Default
// Credentials when it expires, so a deploy that outlasts its token fails
// halfway.
const metadataTokenLife = 30 * time.Minute

const (
	metadataFlavor = "Metadata-Flavor"
	metadataGoogle = "Google"
)

// MetadataHandler answers the few questions Google's client libraries ask
// the metadata server: whether it is there, the default service account's
// address and token, and the universe. The default service account is the
// pinned one, and its token is the one /token gives, with the pinned
// scopes whatever scopes the client asks for, as the real server does with
// the instance's. Everything else, the project included, is not found, so
// the client takes the project from its own configuration.
func MetadataHandler(issuer *Issuer, onMint func(MintEvent) error) http.Handler {
	mux := http.NewServeMux()
	text := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/text")
		w.Write([]byte(body))
	}
	mux.HandleFunc("GET "+MetadataPath+"/instance", func(w http.ResponseWriter, _ *http.Request) {
		text(w, "")
	})
	mux.HandleFunc("GET "+MetadataPath+"/instance/service-accounts/default/email", func(w http.ResponseWriter, _ *http.Request) {
		text(w, issuer.cfg.ServiceAccount)
	})
	mux.HandleFunc("GET "+MetadataPath+"/universe/universe-domain", func(w http.ResponseWriter, _ *http.Request) {
		text(w, "googleapis.com")
	})
	mux.HandleFunc("GET "+MetadataPath+"/instance/service-accounts/default/token", func(w http.ResponseWriter, _ *http.Request) {
		token, err := issuer.IssueLasting(metadataTokenLife, func(t Token) error {
			return onMint(MintEvent{ServiceAccount: t.ServiceAccount, Scopes: t.Scopes})
		})
		var notRecorded RecordError
		switch {
		case errors.As(err, &notRecorded):
			gateway.WriteError(w, http.StatusInternalServerError, err.Error())
		case err != nil:
			gateway.WriteError(w, http.StatusBadGateway, "Google token request failed: "+err.Error())
		default:
			gateway.WriteJSON(w, http.StatusOK, map[string]any{
				"access_token": token.AccessToken,
				"expires_in":   int(token.ExpiresAt.Sub(issuer.now()).Seconds()),
				"token_type":   "Bearer",
			})
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(metadataFlavor, metadataGoogle)
		// The real server refuses a request without the header, which only
		// a client that means to reach it sends.
		if r.Header.Get(metadataFlavor) != metadataGoogle {
			gateway.WriteError(w, http.StatusForbidden, "a metadata request carries Metadata-Flavor: Google")
			return
		}
		mux.ServeHTTP(w, r)
	})
}
