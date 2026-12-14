package whatsapp

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

func SignedRequest(ctx context.Context, authToken, postURL, signedURL string,
	form url.Values) (*http.Request, error) {
	encoded := form.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, postURL,
		strings.NewReader(encoded))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(SignatureHeader, Signature(authToken, signedURL, form))
	return req, nil
}
