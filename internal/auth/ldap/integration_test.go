package ldap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BeatleZhis/AIFolio/internal/auth"
	goldap "github.com/go-ldap/ldap/v3"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// The integration test needs Docker; it is skipped unless AIFOLIO_LDAP_IT=1.
const (
	itBaseDN       = "dc=example,dc=org"
	itAdminDN      = "cn=admin," + itBaseDN
	itAdminPass    = "admin-password"
	itAlicePass    = "alice-password"
	itBobPass      = "bob-password"
	itPeopleDN     = "ou=people," + itBaseDN
	itGroupsDN     = "ou=groups," + itBaseDN
	itAliceDN      = "uid=alice," + itPeopleDN
	itBobDN        = "uid=bob," + itPeopleDN
	itAdminGroupDN = "cn=aifolio-admins," + itGroupsDN
	itEditorsDN    = "cn=editors," + itGroupsDN
)

// itImage describes an OpenLDAP image: env to bootstrap baseDN and the port
// plain LDAP listens on inside the container.
type itImage struct {
	ref  string
	env  map[string]string
	port string
	// finalLog is printed once by the real server after any bootstrap
	// instance that lacks TLS is gone; empty means "port is enough".
	finalLog string
}

var itImages = []itImage{
	{"osixia/openldap:1.5.0", map[string]string{
		// osixia prefixes every setting with LDAP_ (the bare names are ignored
		// and the default admin password stays "admin").
		"LDAP_ORGANISATION": "Example", "LDAP_ADMIN_PASSWORD": itAdminPass, "LDAP_BASE_DN": itBaseDN,
		// The image defaults to demanding client certificates, which no
		// ordinary LDAP client presents.
		"LDAP_TLS_VERIFY_CLIENT": "never",
	}, "389/tcp", "slapd starting"},
	{"bitnami/openldap:latest", map[string]string{
		"LDAP_ROOT": itBaseDN, "LDAP_ADMIN_PASSWORD": itAdminPass,
	}, "1389/tcp", ""},
}

// itServer is the reachable address of the container's LDAP and LDAPS ports.
type itServer struct{ plain, tls string }

// startOpenLDAP pulls the first image that works and returns its addresses.
// A container whose directory cannot be tuned is replaced, not waited out: the
// osixia image now and then comes up in a state where cn=config refuses the
// root identity (err=50) and the suffix is not served, and a minute of
// retries does not get it out of there. A fresh container does.
func startOpenLDAP(ctx context.Context, t *testing.T) itServer {
	t.Helper()
	const attempts = 3
	var errs []error
	for _, img := range itImages {
		ready := []wait.Strategy{wait.ForListeningPort(img.port).WithStartupTimeout(90 * time.Second)}
		if img.finalLog != "" {
			ready = append(ready, wait.ForListeningPort("636/tcp"), wait.ForLog(img.finalLog))
		}
		req := testcontainers.ContainerRequest{
			Image:        img.ref,
			Env:          img.env,
			ExposedPorts: []string{img.port, "636/tcp"},
			WaitingFor:   wait.ForAll(ready...),
		}
		for n := 1; n <= attempts; n++ {
			ctr, server, err := startAndSeed(ctx, t, req, img)
			if err == nil {
				return server
			}
			errs = append(errs, fmt.Errorf("%s (attempt %d of %d): %w", img.ref, n, attempts, err))
			if ctr != nil {
				if logs, _ := ctr.Logs(ctx); logs != nil {
					if b, rerr := io.ReadAll(logs); rerr == nil && len(b) > 2000 {
						t.Logf("container log tail after the failed attempt:\n%s", b[len(b)-2000:])
					}
				}
				_ = ctr.Terminate(ctx)
			}
		}
	}
	t.Fatalf("no OpenLDAP image could be started: %v", errors.Join(errs...))
	return itServer{}
}

// startAndSeed starts one container, waits for its real server and seeds the
// directory. A failure comes back with the container, so the caller can read
// its log and replace it.
func startAndSeed(ctx context.Context, t *testing.T, req testcontainers.ContainerRequest, img itImage) (testcontainers.Container, itServer, error) {
	t.Helper()
	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req, Started: true,
	})
	if err != nil {
		return nil, itServer{}, err
	}
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })
	waitForStableServer(ctx, t, ctr)
	host, err := ctr.Host(ctx)
	if err != nil {
		return ctr, itServer{}, err
	}
	plain, err := ctr.MappedPort(ctx, img.port)
	if err != nil {
		return ctr, itServer{}, err
	}
	tlsPort, err := ctr.MappedPort(ctx, "636/tcp")
	if err != nil {
		return ctr, itServer{}, err
	}
	server := itServer{
		plain: fmt.Sprintf("%s:%d", host, plain.Num()),
		tls:   fmt.Sprintf("%s:%d", host, tlsPort.Num()),
	}
	if err := seedDirectory(ctx, t, ctr, server.plain); err != nil {
		return ctr, server, err
	}
	return ctr, server, nil
}

// waitForStableServer waits until slapd has stopped restarting. The osixia
// image first runs a bootstrap instance that writes the configuration and then
// replaces it with the real one: tuning the bootstrap instance "succeeds" and
// is lost with it, and the test then measures a directory that was never
// tuned. The real server is the one whose process stays.
func waitForStableServer(ctx context.Context, t *testing.T, ctr testcontainers.Container) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	same, last := 0, ""
	for time.Now().Before(deadline) {
		code, out, err := ctr.Exec(ctx, []string{"pidof", "slapd"})
		if err == nil {
			if b, err := io.ReadAll(out); err == nil {
				pid := strings.TrimSpace(string(b))
				if code == 0 && pid != "" && pid == last {
					if same++; same >= 5 {
						return
					}
				} else {
					same, last = 0, pid
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// seedDirectory creates OUs, users and groups over LDAP as the admin and
// lets tuneDirectory open the directory up for the anonymous bind case.
func seedDirectory(ctx context.Context, t *testing.T, ctr testcontainers.Container, addr string) error {
	t.Helper()
	conn, err := dialAdmin(ctx, t, addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetTimeout(opTimeout)
	add := func(dn string, attrs map[string][]string) {
		t.Helper()
		req := goldap.NewAddRequest(dn, nil)
		for _, attr := range goldap.NewEntry(dn, attrs).Attributes {
			req.Attributes = append(req.Attributes, goldap.Attribute{Type: attr.Name, Vals: attr.Values})
		}
		if err := conn.Add(req); err != nil {
			t.Fatalf("add %s: %v", dn, err)
		}
	}
	add(itPeopleDN, map[string][]string{"objectClass": {"organizationalUnit"}, "ou": {"people"}})
	add(itGroupsDN, map[string][]string{"objectClass": {"organizationalUnit"}, "ou": {"groups"}})
	add(itAliceDN, map[string][]string{
		"objectClass": {"inetOrgPerson"}, "uid": {"alice"}, "cn": {"Alice Example"}, "sn": {"Example"},
		"displayName": {"Alice Example"}, "mail": {"alice@example.org"}, "userPassword": {itAlicePass},
	})
	add(itBobDN, map[string][]string{
		"objectClass": {"inetOrgPerson"}, "uid": {"bob"}, "cn": {"Bob"}, "sn": {"Bob"},
		"displayName": {"Bob B."}, "userPassword": {itBobPass},
	})
	// The first tune may be refused by a server still replacing itself (one
	// run saw err=50 on the overlay add); what matters is that the effect
	// lands, and the loop below verifies that and tunes again. Only a tune
	// that never takes is fatal, with the first refusal in the evidence.
	tuneErr := tuneDirectory(ctx, t, ctr)
	add(itAdminGroupDN, map[string][]string{
		"objectClass": {"groupOfNames"}, "cn": {"aifolio-admins"}, "member": {itAliceDN},
	})
	add(itEditorsDN, map[string][]string{
		"objectClass": {"groupOfNames"}, "cn": {"editors"}, "member": {itBobDN},
	})
	// The tuning must be in effect on the server the test will talk to: bob
	// carries memberOf only when the overlay was live when the group was
	// added, and an anonymous read only when the access rule applied. When
	// either is missing the tuning went to an instance that is gone; apply it
	// again to the one that answers now, and fail with evidence if it never
	// takes.
	deadline := time.Now().Add(60 * time.Second)
	var lastErr error
	for attempt := 0; ; attempt++ {
		lastErr = anonymousSeesBob(ctx, addr)
		if lastErr == nil {
			return nil
		} else if attempt%3 == 0 {
			// A re-tune may be refused (an entry that already exists, a server
			// still replacing itself); the effect is what matters, and the
			// deadline reports what was left.
			if terr := tuneDirectory(ctx, t, ctr); terr != nil {
				lastErr = fmt.Errorf("%v (re-tune: %v)", lastErr, terr)
			}
		}
		if time.Now().After(deadline) {
			logs, _ := ctr.Logs(ctx)
			tail := ""
			if logs != nil {
				if b, err := io.ReadAll(logs); err == nil && len(b) > 4000 {
					tail = string(b[len(b)-4000:])
				} else if err == nil {
					tail = string(b)
				}
			}
			if tuneErr != nil {
				lastErr = fmt.Errorf("%v (first tune: %v)", lastErr, tuneErr)
			}
			return fmt.Errorf("the tuning never took effect on the server (%v); container log tail:\n%s", lastErr, tail)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// anonymousSeesBob reads bob's memberOf as nobody: it fails while the access
// rule or the memberOf overlay is not in effect.
func anonymousSeesBob(ctx context.Context, addr string) error {
	var d net.Dialer
	nc, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer nc.Close()
	conn := goldap.NewConn(nc, false)
	conn.Start()
	defer conn.Close()
	conn.SetTimeout(opTimeout)
	// No bind: LDAP's anonymous identity, as the service uses it.
	req := goldap.NewSearchRequest(itBaseDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 10, false,
		"(uid=bob)", []string{"memberOf"}, nil)
	res, err := conn.Search(req)
	if err != nil {
		return err
	}
	for _, e := range res.Entries {
		for _, v := range e.GetAttributeValues("memberOf") {
			if strings.EqualFold(v, itEditorsDN) {
				return nil
			}
		}
	}
	return errors.New("bob has no memberOf for the editors group")
}

// dialAdmin waits for the bootstrap LDIF to land, then binds as the admin.
func dialAdmin(ctx context.Context, t *testing.T, addr string) (*goldap.Conn, error) {
	t.Helper()
	var lastErr error
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var d net.Dialer
		nc, err := d.DialContext(ctx, "tcp", addr)
		if err != nil {
			lastErr = err
		} else {
			conn := goldap.NewConn(nc, false)
			conn.Start()
			conn.SetTimeout(opTimeout)
			if err := conn.Bind(itAdminDN, itAdminPass); err == nil {
				return conn, nil
			} else {
				lastErr = err
			}
			conn.Close()
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil, fmt.Errorf("admin bind never succeeded: %w", lastErr)
}

// tuneDirectory adjusts cn=config through the container's ldapi socket (root
// only): it loads the memberOf overlay so memberOf is populated on users and
// opens read access to everybody, which the image denies by default.
func tuneDirectory(ctx context.Context, t *testing.T, ctr testcontainers.Container) error {
	t.Helper()
	exec := func(args ...string) (string, error) {
		code, out, err := ctr.Exec(ctx, args)
		if err != nil {
			return "", err
		}
		buf, err := io.ReadAll(out)
		if err != nil {
			return "", err
		}
		if code != 0 {
			return "", fmt.Errorf("%v exited %d: %s", args, code, strings.TrimSpace(string(buf)))
		}
		return string(buf), nil
	}
	search := func(base, scope, filter string, attrs ...string) (string, error) {
		return exec(append([]string{"ldapsearch", "-o", "ldif-wrap=no", "-L", "-Y", "EXTERNAL", "-H", "ldapi:///",
			"-b", base, "-s", scope, filter}, attrs...)...)
	}
	dnOf := func(ldif, match string) string {
		for block := range strings.SplitSeq(ldif, "\n\n") {
			if !strings.Contains(block, match) {
				continue
			}
			for line := range strings.SplitSeq(block, "\n") {
				if dn, ok := strings.CutPrefix(line, "dn: "); ok {
					return strings.TrimSpace(dn)
				}
			}
		}
		return ""
	}
	suffixes, err := search("cn=config", "one", "(objectClass=olcDatabaseConfig)", "dn", "olcSuffix")
	if err != nil {
		return err
	}
	database := dnOf(suffixes, "olcSuffix: "+itBaseDN)
	if database == "" {
		return fmt.Errorf("no olcDatabase for %s in:\n%s", itBaseDN, suffixes)
	}
	// The overlay's schema lives in a run-time module that must be loaded
	// before the overlay entry itself can be added.
	modules, err := search("cn=config", "one", "(objectClass=olcModuleList)", "dn", "olcModuleLoad")
	if err != nil {
		return err
	}
	ldif := ""
	switch module, loaded := dnOf(modules, "dn: "), strings.Contains(modules, "memberof"); {
	case module == "":
		ldif += "dn: cn=module{0},cn=config\nchangetype: add\nobjectClass: olcModuleList\nolcModuleLoad: memberof\n\n"
	case !loaded:
		ldif += "dn: " + module + "\nchangetype: modify\nadd: olcModuleLoad\nolcModuleLoad: memberof\n\n"
	}
	overlays, err := search(database, "one", "(objectClass=olcOverlayConfig)", "dn", "olcOverlay")
	if err != nil {
		return err
	}
	if !strings.Contains(overlays, "olcOverlay: memberof") {
		ldif += "dn: olcOverlay=memberof," + database + "\nchangetype: add\n" +
			"objectClass: olcOverlayConfig\nobjectClass: olcMemberOf\nolcOverlay: memberof\n\n"
	}
	ldif += "dn: " + database + "\nchangetype: modify\nreplace: olcAccess\n" +
		"olcAccess: {0}to attrs=userPassword,shadowLastChange by self write by dn=\"" + itAdminDN + "\" write by anonymous auth by * none\n" +
		"olcAccess: {1}to * by dn=\"" + itAdminDN + "\" write by self write by * read\n"
	if err := ctr.CopyToContainer(ctx, []byte(ldif), "/tmp/tune.ldif", 0o644); err != nil {
		return err
	}
	_, err = exec("ldapmodify", "-Y", "EXTERNAL", "-H", "ldapi:///", "-f", "/tmp/tune.ldif")
	return err
}
func itLogin(ctx context.Context, t *testing.T, p *Provider, username, password, next string) (*auth.Identity, string, error, *http.Response) {
	t.Helper()
	form := url.Values{"username": {username}, "password": {password}, "next": {next}}
	req := httptest.NewRequest(http.MethodPost, "/login/ldap", strings.NewReader(form.Encode())).WithContext(ctx)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	id, got, err := p.Finish(rec, req)
	return id, got, err, rec.Result()
}

// mustLogin fails the test with the hidden cause when a login should work.
func mustLogin(ctx context.Context, t *testing.T, p *Provider, username, password, next string) (*auth.Identity, string) {
	t.Helper()
	id, got, err, _ := itLogin(ctx, t, p, username, password, next)
	if err != nil {
		if _, why := p.login(ctx, username, password); why != nil {
			t.Fatalf("login %q: %v (cause: %v)", username, err, why)
		}
		t.Fatalf("login %q: %v", username, err)
	}
	return id, got
}

func TestLoginAgainstOpenLDAP(t *testing.T) {
	if os.Getenv("AIFOLIO_LDAP_IT") != "1" {
		t.Skip("set AIFOLIO_LDAP_IT=1 to run the OpenLDAP integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	server := startOpenLDAP(ctx, t)
	addr := "ldap://" + server.plain
	host := server.plain

	base := func(mut func(*Config)) *Provider {
		cfg := Config{
			URL: addr, BindDN: itAdminDN, BindPassword: itAdminPass, BaseDN: itBaseDN,
			UserFilter:  "(&(objectClass=inetOrgPerson)(uid=%s))",
			GroupBaseDN: itGroupsDN,
			GroupFilter: "(&(objectClass=groupOfNames)(member=%s))",
			RoleGroups:  map[string]string{"AIFOLIO-ADMINS": "admin", itEditorsDN: "editor"},
			StartTLS:    true, InsecureSkipVerify: true,
		}
		mut(&cfg)
		return mustProvider(t, cfg)
	}
	roles := func(id *auth.Identity) []string {
		var out []string
		for _, r := range id.Roles {
			out = append(out, string(r))
		}
		return out
	}

	t.Run("alice with group search and StartTLS", func(t *testing.T) {
		p := base(func(*Config) {})
		id, next := mustLogin(ctx, t, p, "alice", itAlicePass, "/d/1/")
		if id.Issuer != "ldap://"+host || id.Subject != "alice" || id.Email != "alice@example.org" ||
			id.Name != "Alice Example" || id.Via != "ldap" || next != "/d/1/" {
			t.Errorf("identity = %+v next %q", *id, next)
		}
		if got := roles(id); len(got) != 1 || got[0] != "admin" {
			t.Errorf("roles = %v", got)
		}
	})
	t.Run("memberOf without group search", func(t *testing.T) {
		p := base(func(c *Config) { c.GroupBaseDN = ""; c.GroupFilter = "" })
		id, next := mustLogin(ctx, t, p, "bob", itBobPass, "https://evil.example/")
		if !strings.EqualFold(id.Name, "Bob B.") || id.Email != "" || id.Subject != "bob" {
			t.Errorf("bob identity = %+v", *id)
		}
		if got := roles(id); len(got) != 1 || got[0] != "editor" {
			t.Errorf("bob roles = %v, want editor", got)
		}
		if next != "/dashboard" {
			t.Errorf("open-redirect next sanitised to %q", next)
		}
	})
	t.Run("anonymous service bind", func(t *testing.T) {
		p := base(func(c *Config) { c.BindDN, c.BindPassword = "", "" })
		if id, _ := mustLogin(ctx, t, p, "alice", itAlicePass, ""); len(id.Roles) != 1 || id.Roles[0] != "admin" {
			t.Errorf("alice roles = %v", id.Roles)
		}
	})
	t.Run("ldaps", func(t *testing.T) {
		p := base(func(c *Config) {
			c.URL = "ldaps://" + server.tls
			c.StartTLS = false
		})
		mustLogin(ctx, t, p, "alice", itAlicePass, "")
	})
	t.Run("failures are generic", func(t *testing.T) {
		for _, tc := range []struct {
			name, user, pass string
			mut              func(*Config)
		}{
			{"wrong password", "alice", "nope", nil},
			{"unknown user", "nobody", itAlicePass, nil},
			{"empty password", "alice", "", nil},
			{"injection attempt", "*)(uid=*)", itAlicePass, nil},
			{"wrong service password", "alice", itAlicePass, func(c *Config) { c.BindPassword = "wrong" }},
		} {
			p := base(func(c *Config) {
				if tc.mut != nil {
					tc.mut(c)
				}
			})
			id, next, err, _ := itLogin(ctx, t, p, tc.user, tc.pass, "/ok")
			if !errors.Is(err, ErrLoginFailed) || id != nil || next != "" {
				t.Errorf("%s: Finish = %+v, %q, %v", tc.name, id, next, err)
			}
			if err != nil && (tc.user != "" && strings.Contains(err.Error(), tc.user) || tc.pass != "" && strings.Contains(err.Error(), tc.pass)) {
				t.Errorf("%s: error echoes input: %v", tc.name, err)
			}
		}
	})
}
