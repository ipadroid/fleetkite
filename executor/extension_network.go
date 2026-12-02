package executor

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func (h *extensionHost) endpointDial(location string) (func(context.Context, string, string) (net.Conn, error), error) {
	if location == "target" {
		client := h.conn.GetClient()
		if client == nil {
			return nil, fmt.Errorf("target network operation requires active SSH")
		}
		return client.DialContext, nil
	}
	if location != "" && location != "control" {
		return nil, fmt.Errorf("invalid network location")
	}
	return (&net.Dialer{}).DialContext, nil
}

func (h *extensionHost) ProbeNetwork(ctx context.Context, alias string) (extension.ProbeOutcome, error) {
	var outcome extension.ProbeOutcome
	endpoint, approved := h.resources.ProbeEndpoints[alias]
	if !approved {
		return outcome, fmt.Errorf("network probe endpoint is not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return outcome, err
	}
	dial, err := h.endpointDial(endpoint.Location)
	if err != nil {
		return outcome, err
	}
	timeout, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	socket, err := dial(timeout, "tcp", net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port)))
	if err != nil {
		return outcome, ctx.Err()
	}
	defer socket.Close()
	if !endpoint.TLS {
		outcome.Reachable = true
		return outcome, nil
	}
	// Inspect expired/untrusted certificates without treating them as authenticated.
	// The probe sends no application data and reports chain verification separately.
	conn := tls.Client(socket, &tls.Config{ServerName: endpoint.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true})
	if err := conn.HandshakeContext(timeout); err != nil {
		return outcome, ctx.Err()
	}
	peers := conn.ConnectionState().PeerCertificates
	if len(peers) == 0 {
		return outcome, fmt.Errorf("TLS peer presented no certificate")
	}
	outcome.Reachable = true
	leaf := peers[0]
	intermediates := x509.NewCertPool()
	for _, certificate := range peers[1:] {
		intermediates.AddCert(certificate)
	}
	_, verifyErr := leaf.Verify(x509.VerifyOptions{DNSName: endpoint.Host, Intermediates: intermediates})
	outcome.Verified = verifyErr == nil
	outcome.NotAfter = leaf.NotAfter.UTC().Format(time.RFC3339)
	outcome.Issuer = leaf.Issuer.String()
	add := func(name string) {
		if len(outcome.SAN) < 64 && len(name) <= 2048 {
			outcome.SAN = append(outcome.SAN, name)
		}
	}
	for _, name := range leaf.DNSNames {
		add(name)
	}
	for _, addr := range leaf.IPAddresses {
		add(addr.String())
	}
	for _, email := range leaf.EmailAddresses {
		add(email)
	}
	for _, uri := range leaf.URIs {
		add(uri.String())
	}
	return outcome, nil
}
