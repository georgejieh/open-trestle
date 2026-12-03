package chatgpt

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// algorithmRS256 is the one ID token algorithm verified here, and the one
	// OpenAI's discovery document publishes. Any other algorithm, including
	// none and HMAC, is refused.
	algorithmRS256  = "RS256"
	maxIDTokenBytes = 16 << 10
	minRSAKeyBits   = 2048
)

// idClaims are the ID token claims the sign-in uses.
type idClaims struct {
	Issuer          string   `json:"iss"`
	Subject         string   `json:"sub"`
	Audience        audience `json:"aud"`
	AuthorizedParty string   `json:"azp"`
	Expiry          int64    `json:"exp"`
	Nonce           string   `json:"nonce"`
	Email           string   `json:"email"`
}

// audience is the aud claim, which may be one string or a list.
type audience []string

func (a *audience) UnmarshalJSON(data []byte) error {
	var single string
	if json.Unmarshal(data, &single) == nil {
		*a = audience{single}
		return nil
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return err
	}
	*a = list
	return nil
}

// verifyIDToken checks raw's RS256 signature against the key in the
// published JWKS whose kid matches, then its issuer, audience, expiry and
// nonce.
func (c *Client) verifyIDToken(ctx context.Context, jwksURL, raw, clientID, nonce string) (idClaims, error) {
	parts := strings.Split(raw, ".")
	if len(raw) > maxIDTokenBytes || len(parts) != 3 {
		return idClaims{}, fmt.Errorf("%w: not a signed token", ErrInvalidIDToken)
	}
	var header struct {
		Algorithm string          `json:"alg"`
		KeyID     string          `json:"kid"`
		Critical  json.RawMessage `json:"crit"`
	}
	if decodeSegment(parts[0], &header) != nil {
		return idClaims{}, fmt.Errorf("%w: unreadable header", ErrInvalidIDToken)
	}
	if header.Algorithm != algorithmRS256 || header.Critical != nil {
		return idClaims{}, fmt.Errorf("%w: unsupported algorithm", ErrInvalidIDToken)
	}
	if header.KeyID == "" {
		return idClaims{}, fmt.Errorf("%w: no key ID", ErrInvalidIDToken)
	}
	key, err := c.signingKey(ctx, jwksURL, header.KeyID)
	if err != nil {
		return idClaims{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return idClaims{}, fmt.Errorf("%w: unreadable signature", ErrInvalidIDToken)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signature) != nil {
		return idClaims{}, fmt.Errorf("%w: bad signature", ErrInvalidIDToken)
	}
	var claims idClaims
	if decodeSegment(parts[1], &claims) != nil {
		return idClaims{}, fmt.Errorf("%w: unreadable claims", ErrInvalidIDToken)
	}
	switch {
	case claims.Issuer != c.issuer:
		return idClaims{}, fmt.Errorf("%w: wrong issuer", ErrInvalidIDToken)
	case !slices.Contains(claims.Audience, clientID) || len(claims.Audience) > 1 && claims.AuthorizedParty != clientID:
		return idClaims{}, fmt.Errorf("%w: wrong audience", ErrInvalidIDToken)
	case !c.now().Before(time.Unix(claims.Expiry, 0)):
		return idClaims{}, fmt.Errorf("%w: expired", ErrInvalidIDToken)
	case subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(nonce)) != 1:
		return idClaims{}, fmt.Errorf("%w: wrong nonce", ErrInvalidIDToken)
	case claims.Subject == "":
		return idClaims{}, fmt.Errorf("%w: no subject", ErrInvalidIDToken)
	}
	return claims, nil
}

// signingKey fetches the JWKS and returns the one RSA signing key with kid.
func (c *Client) signingKey(ctx context.Context, jwksURL, kid string) (*rsa.PublicKey, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, ErrProtocol
	}
	var set struct {
		Keys []struct {
			KeyType   string `json:"kty"`
			KeyID     string `json:"kid"`
			Use       string `json:"use"`
			Algorithm string `json:"alg"`
			Modulus   string `json:"n"`
			Exponent  string `json:"e"`
		} `json:"keys"`
	}
	if err := c.fetchJSON(request, &set); err != nil {
		return nil, err
	}
	var key *rsa.PublicKey
	for _, candidate := range set.Keys {
		if candidate.KeyID != kid {
			continue
		}
		if key != nil || candidate.KeyType != "RSA" || candidate.Use != "" && candidate.Use != "sig" || candidate.Algorithm != "" && candidate.Algorithm != algorithmRS256 {
			return nil, fmt.Errorf("%w: no usable key for its key ID", ErrInvalidIDToken)
		}
		modulus, errN := base64.RawURLEncoding.DecodeString(candidate.Modulus)
		exponent, errE := base64.RawURLEncoding.DecodeString(candidate.Exponent)
		if errN != nil || errE != nil || len(exponent) == 0 || len(exponent) > 4 {
			return nil, fmt.Errorf("%w: unreadable key", ErrInvalidIDToken)
		}
		e := int(new(big.Int).SetBytes(exponent).Int64())
		n := new(big.Int).SetBytes(modulus)
		if n.BitLen() < minRSAKeyBits || e < 3 || e%2 == 0 {
			return nil, fmt.Errorf("%w: weak key", ErrInvalidIDToken)
		}
		key = &rsa.PublicKey{N: n, E: e}
	}
	if key == nil {
		return nil, fmt.Errorf("%w: no key for its key ID", ErrInvalidIDToken)
	}
	return key, nil
}

func decodeSegment(segment string, target any) error {
	data, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}
