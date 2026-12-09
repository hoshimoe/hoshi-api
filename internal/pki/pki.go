// Package pki implements built-in ECDSA P-256 CA and Hub/Edge mTLS certificate
// generation plus strict TLS 1.3 mTLS configuration loaders.
package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	RoleHub  = "hub"
	RoleEdge = "edge"
)

// InitCA generates a new self-signed ECDSA P-256 root CA in outDir.
func InitCA(outDir, commonName string, validDays int) (certPath, keyPath string, err error) {
	if strings.TrimSpace(commonName) == "" {
		commonName = "hoshi-api-cluster-ca"
	}
	if validDays <= 0 {
		validDays = 3650
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create ca directory: %w", err)
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate ca key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return "", "", err
	}

	now := time.Now().UTC().Add(-5 * time.Minute)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   commonName,
			Organization: []string{"hoshi-api"},
		},
		NotBefore:             now,
		NotAfter:              now.Add(time.Duration(validDays) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", fmt.Errorf("create ca certificate: %w", err)
	}

	certPath = filepath.Join(outDir, "ca.crt")
	keyPath = filepath.Join(outDir, "ca.key")
	if err := writePEMFile(certPath, "CERTIFICATE", der, 0o644); err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("marshal ca key: %w", err)
	}
	if err := writePEMFile(keyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

// Issue signs a hub (ServerAuth + ClientAuth) or edge (ClientAuth) certificate
// using the CA certificate and key located in caDir.
// sans entries may be prefixed with "dns:" or "ip:" (or bare IP/hostname).
func Issue(caDir, outDir, role, name string, sans []string, validDays int) (certPath, keyPath string, err error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role != RoleHub && role != RoleEdge {
		return "", "", fmt.Errorf("role must be %q or %q, got %q", RoleHub, RoleEdge, role)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", errors.New("certificate name (node_id) is required")
	}
	if validDays <= 0 {
		validDays = 825
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", fmt.Errorf("create output directory: %w", err)
	}

	caCert, caKey, err := loadCA(caDir)
	if err != nil {
		return "", "", err
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate leaf key: %w", err)
	}
	serial, err := randomSerial()
	if err != nil {
		return "", "", err
	}

	var dnsNames []string
	var ipAddrs []net.IP
	for _, raw := range sans {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		switch {
		case strings.HasPrefix(s, "ip:"):
			ip := net.ParseIP(strings.TrimPrefix(s, "ip:"))
			if ip == nil {
				return "", "", fmt.Errorf("invalid IP SAN %q", raw)
			}
			ipAddrs = append(ipAddrs, ip)
		case strings.HasPrefix(s, "dns:"):
			dns := strings.TrimPrefix(s, "dns:")
			if dns == "" {
				return "", "", fmt.Errorf("empty DNS SAN %q", raw)
			}
			dnsNames = append(dnsNames, dns)
		default:
			if ip := net.ParseIP(s); ip != nil {
				ipAddrs = append(ipAddrs, ip)
			} else {
				dnsNames = append(dnsNames, s)
			}
		}
	}

	extUsage := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	if role == RoleHub {
		extUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}
		if len(dnsNames) == 0 && len(ipAddrs) == 0 {
			dnsNames = append(dnsNames, "localhost")
			ipAddrs = append(ipAddrs, net.ParseIP("127.0.0.1"), net.ParseIP("::1"))
		}
	}

	now := time.Now().UTC().Add(-5 * time.Minute)
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:         name,
			Organization:       []string{"hoshi-api"},
			OrganizationalUnit: []string{role},
		},
		NotBefore:             now,
		NotAfter:              now.Add(time.Duration(validDays) * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           extUsage,
		BasicConstraintsValid: true,
		DNSNames:              dnsNames,
		IPAddresses:           ipAddrs,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &priv.PublicKey, caKey)
	if err != nil {
		return "", "", fmt.Errorf("sign leaf certificate: %w", err)
	}

	certPath = filepath.Join(outDir, name+".crt")
	keyPath = filepath.Join(outDir, name+".key")
	if err := writePEMFile(certPath, "CERTIFICATE", der, 0o644); err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return "", "", fmt.Errorf("marshal leaf key: %w", err)
	}
	if err := writePEMFile(keyPath, "EC PRIVATE KEY", keyDER, 0o600); err != nil {
		return "", "", err
	}
	return certPath, keyPath, nil
}

// ServerTLSConfig builds a strict TLS 1.3 server config enforcing client cert auth.
func ServerTLSConfig(caFile, certFile, keyFile string) (*tls.Config, error) {
	pool, err := loadCertPool(caFile)
	if err != nil {
		return nil, fmt.Errorf("load server CA %s: %w", caFile, err)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load server keypair: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientCAs:    pool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}, nil
}

// ClientTLSConfig builds a strict TLS 1.3 client config presenting the edge certificate.
func ClientTLSConfig(caFile, certFile, keyFile, serverName string) (*tls.Config, error) {
	pool, err := loadCertPool(caFile)
	if err != nil {
		return nil, fmt.Errorf("load client CA %s: %w", caFile, err)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("load client keypair: %w", err)
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		ServerName:   strings.TrimSpace(serverName),
	}, nil
}

func loadCertPool(caFile string) (*x509.CertPool, error) {
	pemBytes, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pemBytes) {
		return nil, errors.New("no valid PEM certificates found")
	}
	return pool, nil
}

func loadCA(caDir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPEM, err := os.ReadFile(filepath.Join(caDir, "ca.crt"))
	if err != nil {
		return nil, nil, fmt.Errorf("read ca.crt: %w", err)
	}
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return nil, nil, errors.New("invalid PEM in ca.crt")
	}
	caCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse ca.crt: %w", err)
	}

	keyPEM, err := os.ReadFile(filepath.Join(caDir, "ca.key"))
	if err != nil {
		return nil, nil, fmt.Errorf("read ca.key: %w", err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, nil, errors.New("invalid PEM in ca.key")
	}
	caKey, err := x509.ParseECPrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("parse ca.key: %w", err)
	}
	return caCert, caKey, nil
}

func randomSerial() (*big.Int, error) {
	limit := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := rand.Int(rand.Reader, limit)
	if err != nil {
		return nil, fmt.Errorf("generate serial number: %w", err)
	}
	return n, nil
}

func writePEMFile(path, pemType string, der []byte, perm os.FileMode) error {
	data := pem.EncodeToMemory(&pem.Block{Type: pemType, Bytes: der})
	return os.WriteFile(path, data, perm)
}
