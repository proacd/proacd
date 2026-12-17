package git

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

// sshServer serves the repositories of a directory over SSH, like a Git host does: it only answers
// "git-upload-pack" and "git-receive-pack" for the client whose key it was given.
type sshServer struct {
	addr     string
	hostLine string // the known_hosts line of the server
}

func newKey(t *testing.T, passphrase string) (private string, signer gossh.Signer) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase != "" {
		block, err = gossh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	} else {
		block, err = gossh.MarshalPrivateKey(priv, "")
	}
	if err != nil {
		t.Fatal(err)
	}
	signer, err = gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	_ = pub
	return string(pem.EncodeToMemory(block)), signer
}

func startSSH(t *testing.T, client gossh.PublicKey, root string) sshServer {
	t.Helper()
	_, hostSigner := newKey(t, "")
	cfg := &gossh.ServerConfig{
		PublicKeyCallback: func(_ gossh.ConnMetadata, key gossh.PublicKey) (*gossh.Permissions, error) {
			if string(key.Marshal()) == string(client.Marshal()) {
				return &gossh.Permissions{}, nil
			}
			return nil, fmt.Errorf("unknown key")
		},
	}
	cfg.AddHostKey(hostSigner)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serve(conn, cfg, root)
		}
	}()
	addr := l.Addr().String()
	return sshServer{addr: addr, hostLine: knownHostsLine(addr, hostSigner.PublicKey())}
}

func serve(conn net.Conn, cfg *gossh.ServerConfig, root string) {
	_, chans, reqs, err := gossh.NewServerConn(conn, cfg)
	if err != nil {
		_ = conn.Close()
		return
	}
	go gossh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			_ = nc.Reject(gossh.UnknownChannelType, "no")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for r := range creqs {
				if r.Type != "exec" {
					_ = r.Reply(false, nil)
					continue
				}
				_ = r.Reply(true, nil)
				var p struct{ Command string }
				_ = gossh.Unmarshal(r.Payload, &p)
				fields := strings.SplitN(p.Command, " ", 2)
				path := filepath.Join(root, strings.Trim(fields[1], "'/"))
				cmd := exec.Command("git", strings.TrimPrefix(fields[0], "git-"), path)
				cmd.Stdin, cmd.Stdout = ch, ch
				status := uint32(0)
				if err := cmd.Run(); err != nil {
					status = 1
				}
				_, _ = ch.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{status}))
				_ = ch.Close()
				return
			}
		}()
	}
}

func TestSSH(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the git binary is needed to serve the repository over SSH")
	}
	repoPath, _, last := newRepo(t)
	root := filepath.Dir(repoPath)
	name := filepath.Base(repoPath)

	key, signer := newKey(t, "")
	srv := startSSH(t, signer.PublicKey(), root)
	url := fmt.Sprintf("ssh://git@%s/%s", srv.addr, name)
	good := &Auth{SSHPrivateKey: key, KnownHosts: srv.hostLine}
	c := &Client{}
	ctx := context.Background()

	t.Run("reads the repository with the key and the known host", func(t *testing.T) {
		if err := c.Check(ctx, Options{URL: url, Auth: good}); err != nil {
			t.Fatalf("check: %v", err)
		}
		sha, err := c.Fetch(ctx, Options{URL: url, Auth: good}, "main", t.TempDir())
		if err != nil || sha != last {
			t.Fatalf("fetch: %v %s", err, sha)
		}
	})

	t.Run("pushes with it", func(t *testing.T) {
		// A bare repository accepts pushes to the branch checked out.
		if out, err := exec.Command("git", "-C", repoPath, "config", "receive.denyCurrentBranch", "ignore").CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
		sha, err := c.CommitAndPush(ctx, Options{URL: url, Auth: good}, CommitOptions{BaseBranch: "main", PushBranch: "promotion", Message: "promote"}, func(dir string) error {
			return writeFile(filepath.Join(dir, "file.txt"), "three")
		})
		if err != nil || sha == "" {
			t.Fatalf("push: %v %q", err, sha)
		}
	})

	t.Run("refuses a server whose key is not the known one", func(t *testing.T) {
		_, other := newKey(t, "")
		bad := &Auth{SSHPrivateKey: key, KnownHosts: knownHostsLine(srv.addr, other.PublicKey())}
		if err := c.Check(ctx, Options{URL: url, Auth: bad}); err == nil {
			t.Fatal("a server with another host key must be refused")
		}
	})

	t.Run("refuses a key the server does not know", func(t *testing.T) {
		stranger, _ := newKey(t, "")
		if err := c.Check(ctx, Options{URL: url, Auth: &Auth{SSHPrivateKey: stranger, KnownHosts: srv.hostLine}}); err == nil {
			t.Fatal("an unknown key must be refused")
		}
	})

	t.Run("trusts the hub known_hosts when the repository has none", func(t *testing.T) {
		if err := c.Check(ctx, Options{URL: url, Auth: &Auth{SSHPrivateKey: key, HubKnownHosts: srv.hostLine}}); err != nil {
			t.Fatalf("hub known_hosts: %v", err)
		}
		// The repository's own host keys replace the hub's: they are the only ones trusted.
		_, other := newKey(t, "")
		err := c.Check(ctx, Options{URL: url, Auth: &Auth{SSHPrivateKey: key, HubKnownHosts: srv.hostLine, KnownHosts: knownHostsLine(srv.addr, other.PublicKey())}})
		if err == nil || !strings.Contains(err.Error(), "not the one that is trusted") {
			t.Fatalf("repository keys win: %v", err)
		}
	})

	t.Run("refuses a server nobody vouches for and says how to fix it", func(t *testing.T) {
		err := c.Check(ctx, Options{URL: url, Auth: &Auth{SSHPrivateKey: key}})
		if err == nil || !strings.Contains(err.Error(), KnownHostsConfigMap) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("needs a key, and never falls back to an agent", func(t *testing.T) {
		for name, a := range map[string]*Auth{
			"no credentials": nil, "token only": {Token: "x"}, "no key": {KnownHosts: srv.hostLine},
		} {
			err := c.Check(ctx, Options{URL: url, Auth: a})
			if err == nil || !strings.Contains(err.Error(), "SSH") {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})

	t.Run("unlocks a key with its passphrase", func(t *testing.T) {
		locked, lockedSigner := newKey(t, "s3cret")
		srv2 := startSSH(t, lockedSigner.PublicKey(), root)
		url2 := fmt.Sprintf("ssh://git@%s/%s", srv2.addr, name)
		if err := c.Check(ctx, Options{URL: url2, Auth: &Auth{SSHPrivateKey: locked, Passphrase: "s3cret", KnownHosts: srv2.hostLine}}); err != nil {
			t.Fatalf("with the passphrase: %v", err)
		}
		err := c.Check(ctx, Options{URL: url2, Auth: &Auth{SSHPrivateKey: locked, KnownHosts: srv2.hostLine}})
		if err == nil || !strings.Contains(err.Error(), "passphrase") {
			t.Fatalf("without it: %v", err)
		}
		if err := ValidateKey(locked, "wrong"); err == nil {
			t.Fatal("a wrong passphrase must be refused")
		}
	})

	t.Run("checks the known_hosts text", func(t *testing.T) {
		if err := ValidateKnownHosts(srv.hostLine); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"", "# only a comment", "not a host key"} {
			if err := ValidateKnownHosts(bad); err == nil {
				t.Errorf("%q must be refused", bad)
			}
		}
	})
}

func TestSSHAddressesAndBuiltinHosts(t *testing.T) {
	t.Run("knows the public Git hosts", func(t *testing.T) {
		for _, host := range []string{"github.com", "gitlab.com", "bitbucket.org"} {
			cb, err := hostKeyCallback(BuiltinKnownHosts())
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(BuiltinKnownHosts(), host+" ssh-") {
				t.Errorf("no key for %s", host)
			}
			_ = cb
		}
	})
	t.Run("short addresses are SSH too", func(t *testing.T) {
		for url, want := range map[string]bool{
			"git@github.com:acme/app.git": true, "ssh://git@host/x.git": true, "https://github.com/a/b.git": false,
			"http://host/x": false, "/srv/repo": false, "C:/repo": false,
		} {
			if got := IsSSH(url); got != want {
				t.Errorf("IsSSH(%q) = %v", url, got)
			}
		}
		if sshUser("git@github.com:a/b.git", "") != "git" || sshUser("ssh://deploy@h/x", "") != "deploy" || sshUser("ssh://h/x", "") != "git" {
			t.Error("the user comes from the address, then from the credentials, then it is git")
		}
	})
}

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o644) }

// knownHostsLine is how a known_hosts file names a server on a port that is not 22: "[host]:port key".
func knownHostsLine(addr string, key gossh.PublicKey) string {
	host, port, _ := net.SplitHostPort(addr)
	return fmt.Sprintf("[%s]:%s %s", host, port, strings.TrimSpace(string(gossh.MarshalAuthorizedKey(key))))
}
