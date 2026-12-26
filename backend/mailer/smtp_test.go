package mailer

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

const (
	recipient = "zoe@exemple.test"
	username  = "identifiant-smtp"
	password  = "secret-smtp"
)

// fakeServer accepte une connexion et note ce qu'il reçoit.
type fakeServer struct {
	implicitTLS bool
	noStartTLS  bool
	silent      bool
	// replies remplace la réponse à une commande (AUTH, MAIL, RCPT, DATA, ou « . »).
	replies map[string]string

	commands []string // reçues, « clair: » devant celles d'avant le chiffrement
	data     string
	done     chan struct{}
}

func testCertificate(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		IsCA:        true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(parsed)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// start retourne un expéditeur configuré pour ce serveur.
func (f *fakeServer) start(t *testing.T) *SMTPSender {
	t.Helper()
	certificate, pool := testCertificate(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.done = make(chan struct{})
	go func() {
		defer close(f.done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		f.serve(conn, &tls.Config{Certificates: []tls.Certificate{certificate}})
	}()
	t.Cleanup(func() { listener.Close(); <-f.done })

	host, port, _ := net.SplitHostPort(listener.Addr().String())
	sender, err := NewSMTPSender(SMTPConfig{Host: host, Port: port, Username: username, Password: password, From: "Setly <setly@exemple.fr>"})
	if err != nil {
		t.Fatal(err)
	}
	sender.implicitTLS = f.implicitTLS
	sender.tls.RootCAs = pool
	return sender
}

func (f *fakeServer) serve(conn net.Conn, config *tls.Config) {
	if f.silent {
		io.Copy(io.Discard, conn) // jusqu'à ce que le client abandonne
		return
	}
	encrypted := f.implicitTLS
	if encrypted {
		conn = tls.Server(conn, config)
	}
	reader := bufio.NewReader(conn)
	reply := func(command, usual string) {
		if custom, ok := f.replies[command]; ok {
			usual = custom
		}
		io.WriteString(conn, usual+"\r\n")
	}
	reply("", "220 pret")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if encrypted {
			f.commands = append(f.commands, line)
		} else {
			f.commands = append(f.commands, "clair:"+line)
		}
		switch command, _, _ := strings.Cut(line, " "); command {
		case "EHLO":
			if encrypted || f.noStartTLS {
				reply(command, "250-test\r\n250 AUTH PLAIN")
			} else {
				reply(command, "250-test\r\n250 STARTTLS")
			}
		case "STARTTLS":
			reply(command, "220 ok")
			conn = tls.Server(conn, config)
			reader = bufio.NewReader(conn)
			encrypted = true
		case "AUTH":
			reply(command, "235 ok")
		case "DATA":
			reply(command, "354 ok")
			if _, refused := f.replies[command]; refused {
				continue
			}
			content, _ := io.ReadAll(textproto.NewReader(reader).DotReader())
			f.data = string(content)
			reply(".", "250 ok")
		case "QUIT":
			reply(command, "221 ok")
			return
		default:
			reply(command, "250 ok")
		}
	}
}

func (f *fakeServer) received(prefix string) []string {
	var found []string
	for _, command := range f.commands {
		if strings.HasPrefix(strings.TrimPrefix(command, "clair:"), prefix) {
			found = append(found, command)
		}
	}
	return found
}

func TestSMTPSender_Send(t *testing.T) {
	for name, server := range map[string]*fakeServer{"STARTTLS": {}, "TLS direct": {implicitTLS: true}} {
		t.Run(name, func(t *testing.T) {
			sender := server.start(t)
			body := "Bonjour,\n\nÉté : https://setly.test/confirm-email#TOKEN=\n.\nfin\n"
			if err := sender.Send(context.Background(), Message{To: recipient, Subject: "Réessayez", Body: body}); err != nil {
				t.Fatal(err)
			}
			<-server.done

			credentials := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
			for prefix, want := range map[string]string{
				"AUTH": "AUTH PLAIN " + credentials,
				"MAIL": "MAIL FROM:<setly@exemple.fr>",
				"RCPT": "RCPT TO:<" + recipient + ">",
			} {
				if got := server.received(prefix); len(got) != 1 || got[0] != want {
					t.Errorf("%s = %q, attendu %q", prefix, got, want)
				}
			}

			message, err := mail.ReadMessage(strings.NewReader(server.data))
			if err != nil {
				t.Fatal(err)
			}
			if subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject")); err != nil || subject != "Réessayez" {
				t.Errorf("objet = %q, %v", subject, err)
			}
			if got := message.Header.Get("Content-Type"); got != "text/plain; charset=utf-8" {
				t.Errorf("type = %q", got)
			}
			if got := message.Header.Get("From"); got != `"Setly" <setly@exemple.fr>` {
				t.Errorf("expéditeur = %q", got)
			}
			if got := message.Header.Get("To"); got != "<"+recipient+">" {
				t.Errorf("destinataire = %q", got)
			}
			if _, err := message.Header.Date(); err != nil || message.Header.Get("Message-ID") == "" {
				t.Errorf("date ou identifiant absent: %v", err)
			}
			if got, err := io.ReadAll(quotedprintable.NewReader(message.Body)); err != nil || string(got) != body {
				t.Errorf("contenu = %q, %v", got, err)
			}
		})
	}
}

// Même échange qu'un envoi, chiffrement et destinataire compris, mais aucun message.
func TestSMTPSender_Rehearse(t *testing.T) {
	server := &fakeServer{}
	if err := server.start(t).Rehearse(context.Background(), recipient); err != nil {
		t.Fatal(err)
	}
	<-server.done
	if got := server.received("RCPT"); len(got) != 1 || got[0] != "RCPT TO:<"+recipient+">" {
		t.Errorf("destinataire = %q", got)
	}
	if len(server.received("AUTH")) != 1 || len(server.received("DATA")) != 0 || len(server.received("RSET")) != 1 {
		t.Errorf("échange = %q", server.commands)
	}

	refusing := &fakeServer{replies: map[string]string{"RCPT": "550 <" + recipient + ">"}}
	if err := refusing.start(t).Rehearse(context.Background(), recipient); !errors.Is(err, ErrNotSent) || strings.Contains(err.Error(), recipient) {
		t.Errorf("destinataire refusé: %v", err)
	}
	sender, _ := NewSMTPSender(SMTPConfig{Host: "127.0.0.1", Port: "1", From: "setly@exemple.fr"})
	if err := sender.Rehearse(context.Background(), recipient+"\r\nDATA"); err == nil || !strings.Contains(err.Error(), "destinataire invalide") {
		t.Errorf("injection: %v", err)
	}
}

func TestSMTPSender_RequiresTrustedEncryption(t *testing.T) {
	send := func(sender *SMTPSender) error {
		return sender.Send(context.Background(), Message{To: recipient, Subject: "s", Body: "b"})
	}
	assertNothingSent := func(t *testing.T, server *fakeServer, err error) {
		t.Helper()
		<-server.done
		if !errors.Is(err, ErrNotSent) {
			t.Errorf("erreur = %v", err)
		}
		for _, prefix := range []string{"AUTH", "MAIL", "RCPT", "DATA"} {
			if got := server.received(prefix); len(got) != 0 {
				t.Errorf("reçu malgré l'absence de chiffrement: %q", got)
			}
		}
	}

	t.Run("STARTTLS absent", func(t *testing.T) {
		server := &fakeServer{noStartTLS: true}
		assertNothingSent(t, server, send(server.start(t)))
	})
	t.Run("STARTTLS refusé", func(t *testing.T) {
		server := &fakeServer{replies: map[string]string{"STARTTLS": "454 indisponible"}}
		sender := server.start(t)
		// Le serveur de test tente quand même la négociation : seul compte ce qu'il a reçu.
		assertNothingSent(t, server, send(sender))
	})
	for name, implicit := range map[string]bool{"certificat inconnu, STARTTLS": false, "certificat inconnu, TLS direct": true} {
		t.Run(name, func(t *testing.T) {
			server := &fakeServer{implicitTLS: implicit}
			sender := server.start(t)
			sender.tls.RootCAs = x509.NewCertPool()
			err := send(sender)
			assertNothingSent(t, server, err)
			if !strings.Contains(err.Error(), "certificat refusé") {
				t.Errorf("erreur = %v", err)
			}
		})
	}
}

func TestSMTPSender_PortChoosesEncryption(t *testing.T) {
	for port, implicit := range map[string]bool{"465": true, "587": false, "25": false, "2525": false} {
		sender, err := NewSMTPSender(SMTPConfig{Host: "smtp.exemple.test", Port: port, From: "setly@exemple.fr"})
		if err != nil || sender.implicitTLS != implicit {
			t.Errorf("port %s: %+v, %v", port, sender, err)
		}
	}
}

// Les serveurs citent souvent l'adresse ou l'identifiant dans leurs réponses.
func TestSMTPSender_ErrorsCarryNothingSensitive(t *testing.T) {
	leak := " <" + recipient + "> " + username + " " + password + " TOKEN"
	for _, command := range []string{"", "EHLO", "AUTH", "MAIL", "RCPT", "DATA", "."} {
		for kind, reply := range map[string]string{"refus": "550" + leak, "réponse illisible": "???" + leak} {
			t.Run(command+" "+kind, func(t *testing.T) {
				// HELO : essayé par net/smtp après un EHLO refusé.
				server := &fakeServer{implicitTLS: true, replies: map[string]string{command: reply, "HELO": reply}}
				err := server.start(t).Send(context.Background(), Message{To: recipient, Subject: "s", Body: "TOKEN"})
				if !errors.Is(err, ErrNotSent) {
					t.Fatalf("erreur = %v", err)
				}
				for _, secret := range []string{recipient, username, password, "TOKEN"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("l'erreur contient %q: %v", secret, err)
					}
				}
				if kind == "refus" && !strings.Contains(err.Error(), "code 550") {
					t.Errorf("code absent: %v", err)
				}
			})
		}
	}
}

func TestSMTPSender_SilentServerTimesOut(t *testing.T) {
	for name, server := range map[string]*fakeServer{"en clair": {silent: true}, "TLS direct": {silent: true, implicitTLS: true}} {
		t.Run(name, func(t *testing.T) {
			sender := server.start(t)
			sender.timeout = 50 * time.Millisecond
			result := make(chan error, 1)
			go func() {
				result <- sender.Send(context.Background(), Message{To: recipient, Subject: "s", Body: "b"})
			}()
			select {
			case err := <-result:
				if !errors.Is(err, ErrNotSent) || !strings.Contains(err.Error(), "délai dépassé") {
					t.Errorf("erreur = %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("l'envoi n'a pas été abandonné")
			}
		})
	}
}

func TestSMTPSender_NoInjection(t *testing.T) {
	for _, to := range []string{
		"", "zoe", recipient + "\r\nBcc: autre@exemple.test", recipient + "\n", recipient + ", autre@exemple.test",
		"Zoé <" + recipient + ">", "<" + recipient + ">",
	} {
		sender, err := NewSMTPSender(SMTPConfig{Host: "127.0.0.1", Port: "1", From: "setly@exemple.fr"})
		if err != nil {
			t.Fatal(err)
		}
		if err := sender.Send(context.Background(), Message{To: to}); !errors.Is(err, ErrNotSent) || !strings.Contains(err.Error(), "destinataire invalide") {
			t.Errorf("destinataire %q: %v", to, err)
		}
	}

	server := &fakeServer{}
	message := Message{To: recipient, Subject: "a\r\nBcc: autre@exemple.test", Body: "\r\n.\r\nRCPT TO:<autre@exemple.test>\r\n"}
	if err := server.start(t).Send(context.Background(), message); err != nil {
		t.Fatal(err)
	}
	<-server.done
	parsed, err := mail.ReadMessage(strings.NewReader(server.data))
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed.Header["Bcc"]) != 0 || len(server.received("RCPT")) != 1 {
		t.Errorf("en-têtes = %v, destinataires = %v", parsed.Header, server.received("RCPT"))
	}
}

func TestNewSMTPSender_InvalidConfig(t *testing.T) {
	for name, config := range map[string]SMTPConfig{
		"port":       {Host: "h", Port: "valeur-refusee", From: "setly@exemple.fr"},
		"port nul":   {Host: "h", Port: "0", From: "setly@exemple.fr"},
		"expéditeur": {Host: "h", Port: "587", From: "valeur-refusee"},
	} {
		if _, err := NewSMTPSender(config); err == nil || strings.Contains(err.Error(), "valeur-refusee") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
