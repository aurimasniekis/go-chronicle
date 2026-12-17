package apptest_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nats-io/jwt/v2"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nkeys"
)

// pulseServer is a NATS server set up like Pulse: operator and account JWTs,
// JetStream with an EVENTS stream on evt.>, and clients that carry the
// pulse-client tag and publish only where their grants say. go-pulse's own
// test server is internal to that module, so this is the same arrangement
// in a few lines.
type pulseServer struct {
	URL string
	srv *server.Server
	akp nkeys.KeyPair
}

func newPulseServer(t *testing.T) *pulseServer {
	t.Helper()
	okp, _ := nkeys.CreateOperator()
	akp, _ := nkeys.CreateAccount()
	opub, _ := okp.PublicKey()
	apub, _ := akp.PublicKey()

	oc := jwt.NewOperatorClaims(opub)
	oc.Name = "test"
	opJWT, err := oc.Encode(okp)
	if err != nil {
		t.Fatal(err)
	}
	ac := jwt.NewAccountClaims(apub)
	ac.Name = "pulse"
	ac.Limits.JetStreamLimits = jwt.JetStreamLimits{MemoryStorage: -1, DiskStorage: -1, Streams: -1, Consumer: -1}
	acJWT, err := ac.Encode(okp)
	if err != nil {
		t.Fatal(err)
	}
	oclaims, err := jwt.DecodeOperatorClaims(opJWT)
	if err != nil {
		t.Fatal(err)
	}
	skp, _ := nkeys.CreateAccount()
	spub, _ := skp.PublicKey()
	sysJWT, err := jwt.NewAccountClaims(spub).Encode(okp)
	if err != nil {
		t.Fatal(err)
	}
	resolver := &server.MemAccResolver{}
	for pub, tok := range map[string]string{apub: acJWT, spub: sysJWT} {
		if err := resolver.Store(pub, tok); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true,
		TrustedOperators: []*jwt.OperatorClaims{oclaims}, AccountResolver: resolver, SystemAccount: spub,
	})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	if !srv.ReadyForConnections(10 * time.Second) {
		t.Fatal("nats server not ready")
	}
	t.Cleanup(srv.Shutdown)
	p := &pulseServer{URL: srv.ClientURL(), srv: srv, akp: akp}

	admin := p.creds(t, "admin", []string{">"}, []string{">"})
	nc, err := nats.Connect(p.URL, nats.UserJWTAndSeed(admin.jwt, admin.seed))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := js.CreateStream(context.Background(), jetstream.StreamConfig{Name: "EVENTS", Subjects: []string{"evt.>"}, Storage: jetstream.MemoryStorage}); err != nil {
		t.Fatal(err)
	}
	return p
}

type userCreds struct{ file, jwt, seed, id string }

// creds issues a client that publishes to the given subjects.
func (p *pulseServer) creds(t *testing.T, id string, publish, subscribe []string) userCreds {
	t.Helper()
	ukp, _ := nkeys.CreateUser()
	upub, _ := ukp.PublicKey()
	seed, _ := ukp.Seed()
	uc := jwt.NewUserClaims(upub)
	uc.Name = id
	uc.Tags.Add("pulse-client:" + id)
	uc.Pub.Allow.Add(publish...)
	uc.Pub.Allow.Add("$JS.API.>")
	uc.Sub.Allow.Add(subscribe...)
	uc.Sub.Allow.Add(fmt.Sprintf("_INBOX_%s.>", id))
	token, err := uc.Encode(p.akp)
	if err != nil {
		t.Fatal(err)
	}
	file, err := jwt.FormatUserConfig(token, seed)
	if err != nil {
		t.Fatal(err)
	}
	return userCreds{file: string(file), jwt: token, seed: string(seed), id: id}
}
