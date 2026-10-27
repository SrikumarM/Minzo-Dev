// SPDX-License-Identifier: Apache-2.0

// Command githost is the end-to-end harness's git host (ADR 0023): git http-backend over the bare
// repositories under /repos, with TLS on :443 for the server's mirrors and plain http on :80 for
// the driver's pushes and GET /ca.pem. It also answers the repository list calls of the github,
// gitlab and ms-git-repos kinds (see list.go). Its certificate is a self-signed CA for the name githost,
// made at start; test/e2e/run.sh copies ca.pem into the server's system bundle.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log"
	"math/big"
	"net/http"
	"net/http/cgi"
	"time"
)

func main() {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		log.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "githost"},
		DNSNames: []string{"githost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		log.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	backend := &cgi.Handler{Path: "/usr/lib/git-core/git-http-backend",
		Env: []string{"GIT_PROJECT_ROOT=/repos", "GIT_HTTP_EXPORT_ALL=1"}}
	git := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Println(r.Method, r.URL)
		if !serveList(w, r) {
			backend.ServeHTTP(w, r)
		}
	})
	plain := http.NewServeMux()
	plain.HandleFunc("GET /ca.pem", func(w http.ResponseWriter, r *http.Request) { w.Write(ca) })
	plain.Handle("/", git)
	srv := &http.Server{Addr: ":443", Handler: git, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}}
	go func() {
		log.Fatal((&http.Server{Addr: ":80", Handler: plain, ReadHeaderTimeout: 10 * time.Second}).ListenAndServe())
	}()
	log.Println("githost ready")
	log.Fatal(srv.ListenAndServeTLS("", ""))
}
