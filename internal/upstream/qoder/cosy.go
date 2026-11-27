package qoder

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"routenest/internal/deviceflow"
)

// buildCosyHeaders produces the full Cosy-* / Authorization header set for one
// Qoder request. body must be the exact bytes that will be sent (nil / empty
// for GET requests).
//
// The scheme:
//   - AES-128-CBC encrypt a small user-info JSON blob with a fresh 16-character
//     hexadecimal key derived from a UUID;
//   - wrap that AES key with RSA PKCS#1 v1.5 (base64 "cosyKey");
//   - sign payloadB64 + cosyKey + timestamp + raw body + sigPath with MD5.
//
// http.Header canonicalizes field names; Qoder's signature covers values and
// request data, not header-name casing.
func buildCosyHeaders(body []byte, requestURL string, creds Creds) (http.Header, error) {
	if creds.UserID == "" {
		return nil, fmt.Errorf("cosy: user id is empty")
	}
	if creds.AuthToken == "" {
		return nil, fmt.Errorf("cosy: auth token is empty")
	}

	session, err := cosySessionFor(creds)
	if err != nil {
		return nil, err
	}
	cosyKey, info := session.cosyKey, session.info

	requestID, err := newUUID()
	if err != nil {
		return nil, err
	}
	timestamp := fmt.Sprintf("%d", time.Now().Unix())
	payload := cosyPayload{
		Version:     "v1",
		RequestID:   requestID,
		Info:        info,
		CosyVersion: ideVersion,
		IDEVersion:  "",
	}
	payloadJSON, err := marshalCosyPayload(payload)
	if err != nil {
		return nil, fmt.Errorf("cosy: encode payload: %w", err)
	}
	payloadB64 := base64.StdEncoding.EncodeToString(payloadJSON)

	sigPath := computeSigPath(requestURL)
	// Go strings are byte sequences, so plain concatenation preserves the body
	// bytes exactly — the reference builds the same string with latin1, which
	// is the identity mapping for bytes 0..255.
	sigInput := payloadB64 + "\n" + cosyKey + "\n" + timestamp + "\n" + string(body) + "\n" + sigPath
	sig := fmt.Sprintf("%x", md5.Sum([]byte(sigInput)))
	machineID := creds.MachineID
	if machineID == "" {
		machineID, err = newUUID()
		if err != nil {
			return nil, err
		}
	}
	h := http.Header{}
	h.Set("Authorization", "Bearer COSY."+payloadB64+"."+sig)
	h.Set("Cosy-Key", cosyKey)
	h.Set("Cosy-User", creds.UserID)
	h.Set("Cosy-Date", timestamp)
	h.Set("Cosy-Version", ideVersion)
	h.Set("Cosy-Machineid", machineID)
	h.Set("Cosy-Machinetoken", machineToken(creds.UserID))
	h.Set("Cosy-Machinetype", machineType(creds.UserID))
	h.Set("Cosy-Machineos", machineOSValue())
	h.Set("Cosy-Clienttype", clientType)
	h.Set("Cosy-Clientip", "169.254.198.161")
	h.Set("Cosy-Data-Policy", dataPolicy)
	h.Set("Cosy-Business-Product", "cli")
	h.Set("Cosy-Business-Type", "agent")
	h.Set("Cosy-Scene", "assistant")
	h.Set("User-Agent", "undici")
	h.Set("Login-Version", loginVersion)
	return h, nil
}

// cosyUserInfo is the account identity encrypted into the COSY bearer.
type cosyUserInfo struct {
	Aid                string `json:"aid"`
	Name               string `json:"name"`
	OrganizationID     string `json:"organization_id"`
	OrganizationName   string `json:"organization_name"`
	RefreshToken       string `json:"refresh_token"`
	SecurityOAuthToken string `json:"security_oauth_token"`
	UserID             string `json:"uid"`
	UserType           string `json:"user_type"`
	YXUserID           string `json:"yx_uid"`
}

// cosyPayload is the base64-wrapped signing payload.
type cosyPayload struct {
	CosyVersion string `json:"cosyVersion"`
	IDEVersion  string `json:"ideVersion"`
	Info        string `json:"info"`
	RequestID   string `json:"requestId"`
	Version     string `json:"version"`
}

type cosySession struct {
	fingerprint [32]byte
	cosyKey     string
	info        string
}

var (
	cosySessionMu    sync.Mutex
	cosySessionCache = map[string]cosySession{}
)

func cosySessionFor(creds Creds) (cosySession, error) {
	identity, err := marshalCosyUserInfo(creds)
	if err != nil {
		return cosySession{}, fmt.Errorf("cosy: encode user info: %w", err)
	}
	fingerprint := sha256.Sum256(identity)
	cacheKey := fmt.Sprintf("%x", fingerprint)

	cosySessionMu.Lock()
	defer cosySessionMu.Unlock()
	if session, ok := cosySessionCache[cacheKey]; ok && session.fingerprint == fingerprint {
		return session, nil
	}
	aesKey, err := generateAESKey()
	if err != nil {
		return cosySession{}, err
	}
	cosyKey, info, err := encryptUserInfo(aesKey, creds)
	if err != nil {
		return cosySession{}, err
	}
	session := cosySession{fingerprint: fingerprint, cosyKey: cosyKey, info: info}
	cosySessionCache[cacheKey] = session
	return session, nil
}

func marshalCosyUserInfo(creds Creds) ([]byte, error) {
	userType := creds.UserType
	if userType == "" {
		userType = "personal_professional_trial"
	}
	return marshalNoEscape(cosyUserInfo{
		Aid: creds.UserID, Name: creds.Name, OrganizationID: creds.OrgID, OrganizationName: creds.OrgName,
		RefreshToken: creds.RefreshToken, SecurityOAuthToken: creds.AuthToken, UserID: creds.UserID,
		UserType: userType, YXUserID: "",
	})
}

func marshalCosyPayload(payload cosyPayload) ([]byte, error) {
	return marshalNoEscape(payload)
}

// generateAESKey returns 16 lowercase hexadecimal characters from a fresh UUID.
func generateAESKey() (string, error) {
	id, err := newUUID()
	if err != nil {
		return "", err
	}
	return strings.ReplaceAll(id, "-", "")[:16], nil
}

// encryptUserInfo returns (cosyKey, info): the RSA-wrapped AES key and the
// base64 AES-CBC ciphertext of the user-info JSON.
func encryptUserInfo(aesKey string, creds Creds) (cosyKey, info string, err error) {
	plaintext, err := marshalCosyUserInfo(creds)
	if err != nil {
		return "", "", fmt.Errorf("cosy: encode user info: %w", err)
	}

	keyBytes := []byte(aesKey)
	if len(keyBytes) != 16 {
		return "", "", fmt.Errorf("cosy: aes key must be 16 bytes, got %d", len(keyBytes))
	}
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return "", "", fmt.Errorf("cosy: aes cipher: %w", err)
	}
	padded := pkcs7Pad(plaintext, block.BlockSize())
	out := make([]byte, len(padded))
	// The reference reuses the key bytes as the IV. The key is fresh per
	// request, so the IV is unique per request as well.
	cipher.NewCBCEncrypter(block, keyBytes[:block.BlockSize()]).CryptBlocks(out, padded)
	info = base64.StdEncoding.EncodeToString(out)

	pub, err := qoderPublicKey()
	if err != nil {
		return "", "", err
	}
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, pub, keyBytes)
	if err != nil {
		return "", "", fmt.Errorf("cosy: rsa encrypt: %w", err)
	}
	cosyKey = base64.StdEncoding.EncodeToString(wrapped)
	return cosyKey, info, nil
}

// pkcs7Pad always appends 1..blockSize bytes, matching the reference (a full
// block is added when the input is already aligned).
func pkcs7Pad(data []byte, blockSize int) []byte {
	padding := blockSize - len(data)%blockSize
	padded := make([]byte, len(data)+padding)
	copy(padded, data)
	for i := len(data); i < len(padded); i++ {
		padded[i] = byte(padding)
	}
	return padded
}

// computeSigPath strips a leading "/algo" from the URL pathname, matching
// qodercli. Unparseable URLs sign an empty path.
func computeSigPath(requestURL string) string {
	u, err := url.Parse(requestURL)
	if err != nil {
		return ""
	}
	path := u.Path
	if strings.HasPrefix(path, "/algo") {
		return path[len("/algo"):]
	}
	return path
}

var (
	rsaKeyOnce sync.Once
	rsaKeyPub  *rsa.PublicKey
	rsaKeyErr  error
)

// qoderPublicKey parses the embedded COSY RSA public key once.
func qoderPublicKey() (*rsa.PublicKey, error) {
	rsaKeyOnce.Do(func() {
		block, _ := pem.Decode([]byte(qoderRSAPublicKey))
		if block == nil {
			rsaKeyErr = fmt.Errorf("cosy: embedded RSA public key is not PEM")
			return
		}
		parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			rsaKeyErr = fmt.Errorf("cosy: parse RSA public key: %w", err)
			return
		}
		pub, ok := parsed.(*rsa.PublicKey)
		if !ok {
			rsaKeyErr = fmt.Errorf("cosy: embedded key is not RSA")
			return
		}
		rsaKeyPub = pub
	})
	return rsaKeyPub, rsaKeyErr
}

// newUUID delegates to the device-flow helper so the whole repo shares one
// RFC 4122 v4 implementation.
func newUUID() (string, error) {
	return deviceflow.NewUUIDv4()
}
