// Package dkimkeys generates DKIM keys and signs outgoing messages.
package dkimkeys

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"io"
	"strings"

	"github.com/emersion/go-msgauth/dkim"
)

// DefaultSelector is the DKIM selector Burrow uses.
const DefaultSelector = "burrow"

// Generate creates a 2048-bit RSA key. It returns the private key as PEM and
// the public key as base64 DER (the p= value of the DNS record).
func Generate() (privatePEM, publicB64 string, err error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return "", "", err
	}
	privatePEM = string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	return privatePEM, base64.StdEncoding.EncodeToString(pub), nil
}

// TXTRecord returns the DNS TXT value for a public key.
func TXTRecord(publicB64 string) string {
	return "v=DKIM1; k=rsa; p=" + publicB64
}

// ParsePrivate parses a PEM private key.
func ParsePrivate(privatePEM string) (crypto.Signer, error) {
	block, _ := pem.Decode([]byte(privatePEM))
	if block == nil {
		return nil, errors.New("dkim: invalid PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("dkim: key cannot sign")
	}
	return signer, nil
}

// signedHeaders are the header fields covered by Burrow's signatures
// (RFC 6376 section 5.4.1), including common oversigning of From/Subject.
var signedHeaders = []string{
	"From", "From", "Reply-To", "Subject", "Subject", "Date", "To", "Cc",
	"Message-ID", "In-Reply-To", "References", "MIME-Version",
	"Content-Type", "Content-Transfer-Encoding", "List-Unsubscribe", "List-Unsubscribe-Post",
}

// Sign returns the DKIM-Signature header line (ending in CRLF) for msg.
func Sign(msg []byte, domain, selector, privatePEM string) (string, error) {
	signer, err := ParsePrivate(privatePEM)
	if err != nil {
		return "", err
	}
	opts := &dkim.SignOptions{
		Domain:                 domain,
		Selector:               selector,
		Signer:                 signer,
		Hash:                   crypto.SHA256,
		HeaderCanonicalization: dkim.CanonicalizationRelaxed,
		BodyCanonicalization:   dkim.CanonicalizationRelaxed,
		HeaderKeys:             signedHeaders,
	}
	s, err := dkim.NewSigner(opts)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(s, bytes.NewReader(msg)); err != nil {
		s.Close()
		return "", err
	}
	if err := s.Close(); err != nil {
		return "", err
	}
	sig := s.Signature()
	if !strings.HasSuffix(sig, "\r\n") {
		sig += "\r\n"
	}
	return sig, nil
}
