// Package peer is the other side of the tests of Lib.Rpc: grpc-go and
// connect-go, called and serving through Go's generated code.
package peer

import (
	"bufio"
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

// Describe says what a certificate and its key in PEM are, or how they do not
// fit.
func Describe(certificate, key string) (string, error) {
	pair, err := tls.X509KeyPair([]byte(certificate), []byte(key))
	if err != nil {
		return "", err
	}
	c := pair.Leaf
	public, ok := c.PublicKey.(*ecdsa.PublicKey)
	if !ok || c.SerialNumber.Sign() <= 0 || c.SerialNumber.BitLen() > 63 {
		return "", errors.New("another key or serial number")
	}
	if err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature); err != nil {
		return "", err
	}
	return fmt.Sprintf("v%d %s by %s, %s on %s, %s to %s, %d extensions", c.Version, c.Subject, c.Issuer,
		c.SignatureAlgorithm, public.Curve.Params().Name, c.NotBefore.Format(time.RFC3339), c.NotAfter.Format(time.RFC3339),
		len(c.Extensions)), nil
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

// Missing calls the method that no server has.
func Missing(address string) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		_, err := c.Missing(ctx, &wire.Inner{})
		return "", err
	})
}

// Sum sends the numbers from first to last with grpc-go and returns the answer.
// With open it does not say that there are no more, and waits.
func Sum(address string, first, last int32, open bool) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		stream, err := c.Sum(ctx)
		if err != nil {
			return "", err
		}
		for i := first; i <= last; i++ {
			if err := stream.Send(&wire.Inner{Value: i}); err != nil {
				break
			}
		}
		answer := &wire.Inner{}
		if open {
			err = stream.RecvMsg(answer)
		} else {
			answer, err = stream.CloseAndRecv()
		}
		return fmt.Sprint(answer.GetValue()), err
	})
}

// SilentSum begins a stream over HTTP/1.1 in Connect's protocol, sends one
// number, and then nothing more. It returns the answer, which must come all the
// same.
func SilentSum(address string, value int32) (string, error) {
	message, err := proto.Marshal(&wire.Inner{Value: value})
	if err != nil {
		return "", err
	}
	body, send := io.Pipe()
	defer send.Close()
	go send.Write(append(append([]byte{0}, binary.BigEndian.AppendUint32(nil, uint32(len(message)))...), message...))
	request, err := http.NewRequest("POST", "http://"+address+"/everything.v1.Talk/Sum", body)
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/connect+proto")
	transport := &http.Transport{DisableKeepAlives: true}
	response, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if len(answer) < 5 {
		return "", fmt.Errorf("a short answer: %q, %v", answer, err)
	}
	return string(answer[5:]), err
}

// Hasty begins a stream over HTTP/1.1 in gRPC-Web that states a deadline, sends
// nothing, and stays there. It returns how the answer ended, which must come all
// the same.
func Hasty(address string, microseconds int) (string, error) {
	body, send := io.Pipe()
	defer send.Close()
	request, err := http.NewRequest("POST", "http://"+address+"/everything.v1.Talk/Sum", body)
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/grpc-web+proto")
	request.Header.Set("Grpc-Timeout", fmt.Sprintf("%du", microseconds))
	transport := &http.Transport{DisableKeepAlives: true}
	response, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	// 4 is DEADLINE_EXCEEDED.
	if response.Header.Get("Grpc-Status") == "4" || strings.Contains(strings.ToLower(string(answer)), "grpc-status: 4") {
		return "late", err
	}
	return fmt.Sprintf("%v %q", response.Header, answer), err
}

// Leave sends one number and goes away.
func Leave(address string) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		stream, err := c.Double(ctx)
		if err != nil {
			return "", err
		}
		if err := stream.Send(&wire.Inner{Value: 1}); err != nil {
			return "", err
		}
		answer, err := stream.Recv()
		return fmt.Sprint(answer.GetValue()), err
	})
}

// Double sends each number up to one after the answer to the one before.
func Double(address string, upto int32) string {
	return with(address, false, func(ctx context.Context, c wire.TalkClient) (string, error) {
		stream, err := c.Double(ctx)
		if err != nil {
			return "", err
		}
		var got []string
		for i := range upto {
			if err := stream.Send(&wire.Inner{Value: i + 1}); err != nil {
				return "", err
			}
			answer, err := stream.Recv()
			if err != nil {
				return "", err
			}
			got = append(got, fmt.Sprint(answer.Value))
		}
		if err := stream.CloseSend(); err != nil {
			return "", err
		}
		if _, err := stream.Recv(); err != io.EOF {
			return "", fmt.Errorf("the stream went on: %v", err)
		}
		return strings.Join(got, " "), nil
	})
}

// Slow begins a call over HTTP/1.1 and never sends the rest of its message. It
// returns the first line of what the server says.
func Slow(address string) (string, error) {
	c, err := net.Dial("tcp", address)
	if err != nil {
		return "", err
	}
	defer c.Close()
	_, err = io.WriteString(c, "POST /everything.v1.Talk/Echo HTTP/1.1\r\nHost: x\r\n"+
		"Content-Type: application/proto\r\nContent-Length: 100\r\n\r\nabc")
	if err != nil {
		return "", err
	}
	c.SetReadDeadline(time.Now().Add(20 * time.Second))
	line, err := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(line), err
}

// ConnectGo makes a call of each kind with connect-go in one protocol, over
// HTTP/1.1 or HTTP/2, and returns what came back.
func ConnectGo(address string, web, http2, compressed bool) string {
	var options []connect.ClientOption
	if web {
		options = append(options, connect.WithGRPCWeb())
	}
	if compressed {
		options = append(options, connect.WithSendGzip())
	}
	return connectGo(address, http2, options...)
}

func connectGo(address string, http2 bool, options ...connect.ClientOption) string {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(!http2)
	protocols.SetUnencryptedHTTP2(http2)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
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
	upload := connect.NewClient[wire.Inner, wire.Inner](client, base+"Sum", options...).CallClientStream(ctx)
	for i := range int32(3) {
		if err := upload.Send(&wire.Inner{Value: i + 1}); err != nil {
			return err.Error()
		}
	}
	added, err := upload.CloseAndReceive()
	if err != nil {
		return err.Error()
	}
	if added.Msg.Value != 6 {
		return "another sum came back"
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

// LongAnswer makes a call over HTTP/1.1 whose answer takes 300 ms and returns
// the HTTP status and what is wrong with the answer.
func LongAnswer(address string) (int, string, error) {
	message, err := proto.Marshal(&wire.Inner{Value: 102})
	if err != nil {
		return 0, "", err
	}
	code, body, err := post(address, "/everything.v1.Talk/Fail", "application/proto", message)
	if err != nil {
		return 0, "", err
	}
	if !bytes.Equal(message, body) {
		return code, string(body), nil
	}
	return code, "", nil
}

// Json sends a message as JSON and returns the HTTP status and the answer.
func Json(address, method, message string) (int, string, error) {
	code, body, err := post(address, "/everything.v1.Talk/"+method, "application/json", []byte(message))
	return code, string(body), err
}

// Wrong makes a call in Connect's protocol with bytes that are no message and
// returns what comes back.
func Wrong(address, method string, inJson bool) (string, error) {
	codec := &garbage{name: "proto", content: []byte{0x0a}}
	if inJson {
		codec = &garbage{name: "json", content: []byte("x")}
	}
	client := connect.NewClient[wire.Inner, wire.Inner](http.DefaultClient, "http://"+address+"/everything.v1.Talk/"+method, connect.WithCodec(codec))
	if method == "Echo" {
		_, err := client.CallUnary(context.Background(), connect.NewRequest(&wire.Inner{}))
		return fmt.Sprint(err), nil
	}
	stream, err := client.CallServerStream(context.Background(), connect.NewRequest(&wire.Inner{}))
	if err != nil {
		return "", err
	}
	defer stream.Close()
	for stream.Receive() {
	}
	return fmt.Sprint(stream.Err()), nil
}

// garbage writes every message as the same bytes.
type garbage struct {
	name    string
	content []byte
}

func (g *garbage) Name() string                { return g.name }
func (g *garbage) Marshal(any) ([]byte, error) { return g.content, nil }
func (g *garbage) Unmarshal([]byte, any) error { return nil }

// ConnectGoJson is ConnectGo over HTTP/2 with messages in JSON.
func ConnectGoJson(address string) string {
	return connectGo(address, true, connect.WithProtoJSON())
}

// Block takes so long and cannot be cancelled.
func Block(milliseconds int) { time.Sleep(time.Duration(milliseconds) * time.Millisecond) }

// Patient makes a call in gRPC that states a deadline of 50 ms and waits for the
// server however long it takes. It returns the status that the server gave. With
// leave it states no deadline and goes away when the first answer comes.
func Patient(address, method string, value int32, leave bool) (string, error) {
	message, err := proto.Marshal(&wire.Inner{Value: value})
	if err != nil {
		return "", err
	}
	frame := append([]byte{0}, binary.BigEndian.AppendUint32(nil, uint32(len(message)))...)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, "POST", "http://"+address+"/everything.v1.Talk/"+method, bytes.NewReader(append(frame, message...)))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/grpc")
	request.Header.Set("Te", "trailers")
	if !leave {
		request.Header.Set("Grpc-Timeout", "50m")
	}
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	defer transport.CloseIdleConnections()
	response, err := transport.RoundTrip(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if leave {
		_, err := io.ReadFull(response.Body, make([]byte, 1))
		return "", err
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		return "", err
	}
	if status := response.Header.Get("Grpc-Status"); status != "" {
		return status, nil
	}
	return response.Trailer.Get("Grpc-Status"), nil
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

// Breaking starts a server that answers with one message and then goes away
// without ending its stream, in one of several ways.
func Breaking(how string) (uint16, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	server := &http.Server{Protocols: protocols}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/grpc+proto")
		w.Write([]byte{0, 0, 0, 0, 2, 8, 1})
		if how == "half" {
			w.Write([]byte{0, 0, 0})
		}
		w.(http.Flusher).Flush()
		switch how {
		case "no trailers":
			return
		case "goaway":
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			server.Shutdown(ctx)
		}
		go server.Close()
		<-r.Context().Done()
	})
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

// Old is a connect-go server that speaks HTTP/1.1 only.
type Old struct {
	Port   uint16
	server *http.Server
	left   chan string
}

// ServeOld starts one on a free port, or on a Unix socket when there is a path.
func ServeOld(socket string) (*Old, error) {
	network, address := "tcp", "127.0.0.1:0"
	if socket != "" {
		network, address = "unix", socket
	}
	listener, err := net.Listen(network, address)
	if err != nil {
		return nil, err
	}
	old := &Old{left: make(chan string, 1000)}
	if tcp, ok := listener.Addr().(*net.TCPAddr); ok {
		old.Port = uint16(tcp.Port)
	}
	mux := http.NewServeMux()
	for method, handler := range map[string]http.Handler{
		"Echo": connect.NewUnaryHandlerSimple("/everything.v1.Talk/Echo", func(ctx context.Context, m *wire.Everything) (*wire.Everything, error) {
			info, _ := connect.CallInfoForHandlerContext(ctx)
			if info.RequestHeader().Get("x-ask") != "" {
				until, ok := ctx.Deadline()
				left := time.Until(until)
				return &wire.Everything{String_: fmt.Sprint(info.Peer().Protocol, " ", ok && left > 25*time.Second && left < 31*time.Second)}, nil
			}
			return m, nil
		}),
		"Fail": connect.NewUnaryHandlerSimple("/everything.v1.Talk/Fail", func(ctx context.Context, m *wire.Inner) (*wire.Inner, error) {
			if m.Value == 100 {
				<-ctx.Done()
				old.left <- ctx.Err().Error()
				return nil, ctx.Err()
			}
			return nil, connect.NewError(connect.Code(m.Value), errors.New("as asked"))
		}),
		// Goes away without a word after an 8.
		"Count": connect.NewServerStreamHandlerSimple("/everything.v1.Talk/Count", func(ctx context.Context, m *wire.Inner, stream *connect.ServerStream[wire.Inner]) error {
			for i := range m.Value {
				if err := stream.Send(&wire.Inner{Value: i + 1}); err != nil {
					return err
				}
			}
			switch m.Value {
			case 7:
				<-ctx.Done()
				old.left <- ctx.Err().Error()
			case 8:
				panic(http.ErrAbortHandler)
			case 9:
				return connect.NewError(connect.CodeAborted, errors.New("after nine"))
			}
			return nil
		}),
	} {
		mux.Handle("/everything.v1.Talk/"+method, handler)
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	old.server = &http.Server{Handler: mux, Protocols: protocols}
	go old.server.Serve(listener)
	return old, nil
}

// Stop ends the server and its calls.
func (o *Old) Stop() { o.server.Close() }

// Left waits for a call to be cancelled and says how.
func (o *Old) Left() string { return whoLeft(o.left) }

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
	s := &Server{uint16(listener.Addr().(*net.TCPAddr).Port), grpc.NewServer(options...), make(chan string, 1000)}
	wire.RegisterTalkServer(s.server, talk{left: s.left})
	go s.server.Serve(listener)
	return s, nil
}

// Stop ends the server and its calls.
func (s *Server) Stop() { s.server.Stop() }

// Left waits for a call to be cancelled and says how.
func (s *Server) Left() string { return whoLeft(s.left) }

func whoLeft(left chan string) string {
	select {
	case how := <-left:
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

// Sum refuses the number 9 at once, and answers at once when it gets an 8.
func (t talk) Sum(stream grpc.ClientStreamingServer[wire.Inner, wire.Inner]) error {
	sum := int32(0)
	for {
		m, err := stream.Recv()
		switch {
		case err == io.EOF || err == nil && m.Value == 8:
			return stream.SendAndClose(&wire.Inner{Value: sum})
		case err != nil:
			t.left <- status.Code(err).String()
			return err
		case m.Value == 9:
			return status.Error(codes.Aborted, "nine")
		}
		sum += m.Value
	}
}

// Double ends at a 9.
func (t talk) Double(stream grpc.BidiStreamingServer[wire.Inner, wire.Inner]) error {
	for {
		m, err := stream.Recv()
		if err == io.EOF || err == nil && m.Value == 9 {
			return nil
		}
		if err != nil {
			t.left <- status.Code(err).String()
			return err
		}
		if err := stream.Send(&wire.Inner{Value: 2 * m.Value}); err != nil {
			return err
		}
	}
}

func (t talk) Fail(ctx context.Context, m *wire.Inner) (*wire.Inner, error) {
	if m.Value == 100 {
		<-ctx.Done()
		t.left <- ctx.Err().Error()
		return nil, ctx.Err()
	}
	return nil, status.Error(codes.Code(m.Value), "as asked")
}
