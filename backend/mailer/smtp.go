package mailer

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

const (
	// Port réservé au TLS dès la connexion. Tous les autres doivent proposer STARTTLS.
	implicitTLSPort = "465"
	sendTimeout     = 10 * time.Second
)

type SMTPConfig struct {
	Host     string
	Port     string
	Username string
	Password string
	// From est une adresse, avec ou sans nom : « Setly <ne-pas-repondre@exemple.fr> ».
	From string
}

// SMTPSender n'envoie rien, identifiants compris, sur une connexion non chiffrée.
type SMTPSender struct {
	config      SMTPConfig
	from        *mail.Address
	domain      string
	implicitTLS bool
	tls         *tls.Config
	timeout     time.Duration
}

// NewSMTPSender ne se connecte pas. Ses erreurs ne citent pas les valeurs refusées.
func NewSMTPSender(config SMTPConfig) (*SMTPSender, error) {
	if port, err := strconv.ParseUint(config.Port, 10, 16); err != nil || port == 0 {
		return nil, errors.New("SMTP_PORT n'est pas un port valide")
	}
	from, err := mail.ParseAddress(config.From)
	if err != nil {
		return nil, errors.New("SMTP_FROM n'est pas une adresse valide")
	}
	return &SMTPSender{
		config:      config,
		from:        from,
		domain:      from.Address[strings.LastIndex(from.Address, "@")+1:],
		implicitTLS: config.Port == implicitTLSPort,
		tls:         &tls.Config{ServerName: config.Host, MinVersion: tls.VersionTLS12},
		timeout:     sendTimeout,
	}, nil
}

func (s *SMTPSender) Send(ctx context.Context, message Message) error {
	to, err := parseRecipient(message.To)
	if err != nil {
		return err
	}
	data, err := s.compose(to, message)
	if err != nil {
		return failure("composition", err)
	}
	return s.deliver(ctx, to, data)
}

func (s *SMTPSender) Rehearse(ctx context.Context, to string) error {
	recipient, err := parseRecipient(to)
	if err != nil {
		return err
	}
	return s.deliver(ctx, recipient, nil)
}

// parseRecipient n'accepte qu'un destinataire : rien ne doit pouvoir ajouter une ligne ou
// une adresse.
func parseRecipient(address string) (*mail.Address, error) {
	to, err := mail.ParseAddress(address)
	if err != nil || to.Address != address || strings.ContainsAny(address, "\r\n") {
		return nil, fmt.Errorf("%w: destinataire invalide", ErrNotSent)
	}
	return to, nil
}

// deliver remet le message au serveur. Sans contenu, elle abandonne juste avant.
func (s *SMTPSender) deliver(ctx context.Context, to *mail.Address, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	tcpConn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.config.Host, s.config.Port))
	if err != nil {
		return failure("connexion", err)
	}
	defer tcpConn.Close()
	// Le délai couvre tout l'échange, même avec un serveur qui se tait.
	stop := context.AfterFunc(ctx, func() { tcpConn.SetDeadline(time.Now()) })
	defer stop()

	conn := tcpConn
	if s.implicitTLS {
		tlsConn := tls.Client(tcpConn, s.tls)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return failure("TLS", err)
		}
		conn = tlsConn
	}
	client, err := smtp.NewClient(conn, s.config.Host)
	if err != nil {
		return failure("accueil", err)
	}
	defer client.Close()
	if err := client.Hello(s.domain); err != nil {
		return failure("EHLO", err)
	}
	if !s.implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("%w: le serveur ne propose pas de connexion chiffrée", ErrNotSent)
		}
		if err := client.StartTLS(s.tls); err != nil {
			return failure("STARTTLS", err)
		}
	}
	if err := client.Auth(smtp.PlainAuth("", s.config.Username, s.config.Password, s.config.Host)); err != nil {
		return failure("authentification", err)
	}
	if err := client.Mail(s.from.Address); err != nil {
		return failure("expéditeur", err)
	}
	if err := client.Rcpt(to.Address); err != nil {
		return failure("destinataire", err)
	}
	if data == nil {
		client.Reset()
		client.Quit()
		return nil
	}
	writer, err := client.Data()
	if err != nil {
		return failure("DATA", err)
	}
	if _, err := writer.Write(data); err != nil {
		return failure("contenu", err)
	}
	if err := writer.Close(); err != nil {
		return failure("contenu", err)
	}
	// Le message est accepté : une erreur ici ne doit pas faire croire à un échec.
	client.Quit()
	return nil
}

func (s *SMTPSender) compose(to *mail.Address, message Message) ([]byte, error) {
	var data bytes.Buffer
	for _, header := range [][2]string{
		{"From", s.from.String()},
		{"To", to.String()},
		// Encodé dès qu'il contient autre chose que de l'ASCII imprimable, donc un saut de ligne.
		{"Subject", mime.QEncoding.Encode("utf-8", message.Subject)},
		{"Date", time.Now().Format(time.RFC1123Z)},
		{"Message-ID", "<" + rand.Text() + "@" + s.domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		fmt.Fprintf(&data, "%s: %s\r\n", header[0], header[1])
	}
	data.WriteString("\r\n")

	body := quotedprintable.NewWriter(&data)
	if _, err := body.Write([]byte(message.Body)); err != nil {
		return nil, err
	}
	if err := body.Close(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

// failure ne garde de l'erreur que ce qui peut être journalisé. Le texte d'une réponse
// SMTP cite souvent le destinataire ou l'identifiant : seul son code est repris.
func failure(step string, err error) error {
	var reply *textproto.Error
	var timeout net.Error
	var dns *net.DNSError
	var certificate *tls.CertificateVerificationError
	reason := fmt.Sprintf("%T", err)
	switch {
	case errors.As(err, &reply):
		reason = fmt.Sprintf("code %d", reply.Code)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout():
		reason = "délai dépassé"
	case errors.As(err, &dns):
		reason = "serveur introuvable"
	case errors.As(err, &certificate):
		reason = "certificat refusé"
	}
	return fmt.Errorf("%w: %s: %s", ErrNotSent, step, reason)
}
