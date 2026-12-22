// Package peer is the other side of the tests of Lib.Rpc: grpc-go and
// connect-go, called and serving through Go's generated code.
package peer

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"example.org/wrappers/wire"
)

// FreePort is a port nobody listens on.
func FreePort() (uint16, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return uint16(l.Addr().(*net.TCPAddr).Port), nil
}

// Answers waits until something listens at the address: host:port or a path.
func Answers(address string) bool {
	network := "tcp"
	if strings.HasPrefix(address, "/") {
		network = "unix"
	}
	for range 200 {
		c, err := net.DialTimeout(network, address, time.Second)
		if err == nil {
			c.Close()
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// Certificate writes a certificate for localhost and its key into the folder
// and returns the certificate in DER.
func Certificate(folder string) ([]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "localhost"},
		DNSNames:     []string{"localhost"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return der, errors.Join(
		os.WriteFile(filepath.Join(folder, "cert.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600),
		os.WriteFile(filepath.Join(folder, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0o600),
	)
}

func dial(address string, secure bool) (*grpc.ClientConn, error) {
	c := insecure.NewCredentials()
	if secure {
		c = credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})
	}
	if strings.HasPrefix(address, "/") {
		address = "unix://" + address
	}
	return grpc.NewClient(address, grpc.WithTransportCredentials(c))
}

func with(address string, secure bool, call func(context.Context, wire.TalkClient) (string, error)) string {
	conn, err := dial(address, secure)
	if err != nil {
		return err.Error()
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := call(ctx, wire.NewTalkClient(conn))
	if err != nil {
		s := status.Convert(err)
		return fmt.Sprintf("%s: %s", s.Code(), s.Message())
	}
	return out
}

// Echo sends the text and the header x-ask with grpc-go and returns the text
// that comes back, or the code and message of the failure.
func Echo(address string, secure bool, text, ask string) string {
	return with(address, secure, func(ctx context.Context, c wire.TalkClient) (string, error) {
		if ask != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "x-ask", ask, "x-ask", "again")
		}
		answer, err := c.Echo(ctx, &wire.Everything{String_: text})
		return answer.GetString_(), err
	})
}

// Fail calls Fail with grpc-go, waiting at most so many milliseconds.
func Fail(address string, value int32, milliseconds int) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, time.Duration(milliseconds)*time.Millisecond)
		defer cancel()
		answer, err := c.Fail(ctx, &wire.Inner{Value: value})
		return fmt.Sprint(answer.GetValue()), err
	})
}

// Count returns the numbers of the stream with grpc-go, leaving after so many.
func Count(address string, upto int32, most int) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := c.Count(ctx, &wire.Inner{Value: upto})
		if err != nil {
			return "", err
		}
		var got []string
		for len(got) < most {
			m, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				return "", err
			}
			got = append(got, fmt.Sprint(m.Value))
		}
		return strings.Join(got, " "), nil
	})
}

// Upload calls the method that no Kelp server has.
func Upload(address string) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		stream, err := c.Upload(ctx)
		if err != nil {
			return "", err
		}
		_, err = stream.CloseAndRecv()
		return "", err
	})
}

// ConnectGo makes the three calls with connect-go in one protocol, over
// HTTP/1.1 or HTTP/2, and returns what came back.
func ConnectGo(address string, web, http2, compressed bool) string {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(!http2)
	protocols.SetUnencryptedHTTP2(http2)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	var options []connect.ClientOption
	if web {
		options = append(options, connect.WithGRPCWeb())
	}
	if compressed {
		options = append(options, connect.WithSendGzip())
	}
	ctx, base := context.Background(), "http://"+address+"/everything.v1.Talk/"

	text := strings.Repeat("long ", 2000)
	echoed, err := connect.NewClient[wire.Everything, wire.Everything](client, base+"Echo", options...).
		CallUnary(ctx, connect.NewRequest(&wire.Everything{String_: text}))
	if err != nil {
		return err.Error()
	}
	if echoed.Msg.String_ != text {
		return "another text came back"
	}
	stream, err := connect.NewClient[wire.Inner, wire.Inner](client, base+"Count", options...).
		CallServerStream(ctx, connect.NewRequest(&wire.Inner{Value: 3}))
	if err != nil {
		return err.Error()
	}
	defer stream.Close()
	sum := int32(0)
	for stream.Receive() {
		sum += stream.Msg().Value
	}
	if err := stream.Err(); err != nil {
		return err.Error()
	}
	_, err = connect.NewClient[wire.Inner, wire.Inner](client, base+"Fail", options...).
		CallUnary(ctx, connect.NewRequest(&wire.Inner{Value: 5}))
	return fmt.Sprintf("%d, %v", sum, err)
}

// post sends one HTTP/1.1 request the way a program without a library does.
func post(address, path, contentType string, body []byte) (int, []byte, error) {
	request, err := http.NewRequest("POST", "http://"+address+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("x-grpc-web", "1")
	transport := &http.Transport{DisableKeepAlives: true}
	response, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	if response.ProtoMajor != 1 {
		return 0, nil, errors.New("not HTTP/1.1")
	}
	answer, err := io.ReadAll(response.Body)
	return response.StatusCode, answer, err
}

// Ship sends a message in gRPC-Web by hand, as log shippers do, and returns
// the HTTP status, the text of the message in the answer and the trailers.
func Ship(address, text string) (int, string, string, error) {
	message, err := proto.Marshal(&wire.Everything{String_: text})
	if err != nil {
		return 0, "", "", err
	}
	frame := append([]byte{0}, binary.BigEndian.AppendUint32(nil, uint32(len(message)))...)
	code, body, err := post(address, "/everything.v1.Talk/Echo", "application/grpc-web+proto", append(frame, message...))
	if err != nil {
		return 0, "", "", err
	}
	answer, trailers := &wire.Everything{}, ""
	for len(body) >= 5 {
		end := 5 + int(binary.BigEndian.Uint32(body[1:5]))
		if body[0] == 0x80 {
			trailers = string(body[5:end])
		} else if err := proto.Unmarshal(body[5:end], answer); err != nil {
			return 0, "", "", err
		}
		body = body[end:]
	}
	return code, answer.String_, strings.ToLower(strings.TrimSpace(trailers)), nil
}

// Json sends a message as JSON and returns the HTTP status and the answer.
func Json(address string) (int, string, error) {
	code, body, err := post(address, "/everything.v1.Talk/Echo", "application/json", []byte("{}"))
	return code, string(body), err
}

// Headers sends a header of so many bytes over HTTP/1.1 or HTTP/2 and returns
// the HTTP status.
func Headers(address string, size int, http2 bool) (int, error) {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(!http2)
	protocols.SetUnencryptedHTTP2(http2)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	request, err := http.NewRequest("GET", "http://"+address+"/none", nil)
	if err != nil {
		return 0, err
	}
	request.Header.Set("x-long", strings.Repeat("x", size))
	response, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(request)
	if err != nil {
		return 0, err
	}
	defer response.Body.Close()
	return response.StatusCode, nil
}

// Redirect starts a server that sends every call to the address. It ends with
// the process.
func Redirect(address string) (uint16, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{Protocols: protocols, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+address+r.URL.Path, http.StatusTemporaryRedirect)
	})}
	go server.Serve(listener)
	return uint16(listener.Addr().(*net.TCPAddr).Port), nil
}

// Hold opens so many connections and returns how many of them get an answer to
// a request. Those beyond the allowed ones wait for one half a second.
func Hold(address string, count, allowed int) (int, error) {
	answered := 0
	for range count {
		c, err := net.Dial("tcp", address)
		if err != nil {
			return 0, err
		}
		defer c.Close()
		if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			return 0, err
		}
		wait := 20 * time.Second
		if answered == allowed {
			wait = 500 * time.Millisecond
		}
		c.SetReadDeadline(time.Now().Add(wait))
		if _, err := c.Read(make([]byte, 1)); err == nil {
			answered++
		}
	}
	return answered, nil
}

type talk struct {
	wire.UnimplementedTalkServer
	left chan string
}

// Server is a grpc-go server.
type Server struct {
	Port   uint16
	server *grpc.Server
	left   chan string
}

// Serve starts a grpc-go server, with TLS when there is a folder with a
// certificate.
func Serve(folder string) (*Server, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var options []grpc.ServerOption
	if folder != "" {
		c, err := credentials.NewServerTLSFromFile(filepath.Join(folder, "cert.pem"), filepath.Join(folder, "key.pem"))
		if err != nil {
			return nil, err
		}
		options = append(options, grpc.Creds(c))
	}
	s := &Server{uint16(listener.Addr().(*net.TCPAddr).Port), grpc.NewServer(options...), make(chan string, 16)}
	wire.RegisterTalkServer(s.server, talk{left: s.left})
	go s.server.Serve(listener)
	return s, nil
}

// Stop ends the server and its calls.
func (s *Server) Stop() { s.server.Stop() }

// Left waits for a call to be cancelled and says how.
func (s *Server) Left() string {
	select {
	case how := <-s.left:
		return how
	case <-time.After(10 * time.Second):
		return "nobody left"
	}
}

// Echo answers with the text, or, asked by x-ask, with what it knows of the
// caller.
func (talk) Echo(ctx context.Context, m *wire.Everything) (*wire.Everything, error) {
	in, _ := metadata.FromIncomingContext(ctx)
	switch strings.Join(in.Get("x-ask"), ",") {
	case "deadline":
		until, ok := ctx.Deadline()
		left := time.Until(until)
		return &wire.Everything{String_: fmt.Sprint(ok && left > 25*time.Second && left < 31*time.Second)}, nil
	case "port":
		p, _ := peer.FromContext(ctx)
		return &wire.Everything{String_: fmt.Sprint(p.Addr.(*net.TCPAddr).Port < 1024)}, nil
	}
	return m, nil
}

func (t talk) Count(m *wire.Inner, stream grpc.ServerStreamingServer[wire.Inner]) error {
	for i := range m.Value {
		if err := stream.Send(&wire.Inner{Value: i + 1}); err != nil {
			return err
		}
	}
	if m.Value == 7 {
		<-stream.Context().Done()
		t.left <- stream.Context().Err().Error()
	}
	if m.Value == 9 {
		return status.Error(codes.Aborted, "after nine")
	}
	return nil
}

func (t talk) Fail(ctx context.Context, m *wire.Inner) (*wire.Inner, error) {
	if m.Value == 100 {
		<-ctx.Done()
		t.left <- ctx.Err().Error()
		return nil, ctx.Err()
	}
	return nil, status.Error(codes.Code(m.Value), "as asked")
}
