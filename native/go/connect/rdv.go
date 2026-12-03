package connect

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Ordered public broker list. The PC holds a rendezvous on every broker; the
// phone tries them in this order and meets the PC on the first both can reach.
var PublicRDVEndpoints = []struct {
	Host string
	Port int
}{
	{"broker.emqx.io", 1883},
	{"broker.hivemq.com", 1883},
	{"test.mosquitto.org", 1883},
}

const (
	KeepaliveS  = 30
	PingEveryS  = 12 * time.Second
	ClientIDLen = 16

	mqttConnect    = 0x10
	mqttConnack    = 0x20
	mqttPublish    = 0x30
	mqttPuback     = 0x40
	mqttSubscribe  = 0x80
	mqttSuback     = 0x90
	mqttPingreq    = 0xC0
	mqttPingresp   = 0xD0
	mqttDisconnect = 0xE0
)

var (
	// ErrMQTT is a codec / session failure (fail closed).
	ErrMQTT = errors.New("mqtt error")

	pingReqPacket    = []byte{mqttPingreq, 0x00}
	pingRespPacket   = []byte{mqttPingresp, 0x00}
	disconnectPacket = []byte{mqttDisconnect, 0x00}
)

// EncodeVarint encodes an MQTT remaining-length varint (1..4 bytes).
func EncodeVarint(value int) ([]byte, error) {
	if value < 0 || value > 268435455 {
		return nil, fmt.Errorf("%w: varint out of range: %d", ErrMQTT, value)
	}
	out := make([]byte, 0, 4)
	for {
		b := byte(value % 128)
		value /= 128
		if value > 0 {
			b |= 0x80
		}
		out = append(out, b)
		if value == 0 {
			return out, nil
		}
	}
}

// DecodeVarint returns (value, bytesConsumed) from data[offset:].
func DecodeVarint(data []byte, offset int) (int, int, error) {
	value := 0
	multiplier := 1
	i := offset
	for {
		if i >= len(data) {
			return 0, 0, fmt.Errorf("%w: truncated varint", ErrMQTT)
		}
		b := data[i]
		value += int(b&0x7F) * multiplier
		if b&0x80 == 0 {
			return value, i - offset + 1, nil
		}
		if multiplier > 128*128*128 {
			return 0, 0, fmt.Errorf("%w: varint too long", ErrMQTT)
		}
		multiplier *= 128
		i++
	}
}

func utf8Field(text string) ([]byte, error) {
	raw := []byte(text)
	if len(raw) > 65535 {
		return nil, fmt.Errorf("%w: MQTT string too long", ErrMQTT)
	}
	out := make([]byte, 2+len(raw))
	binary.BigEndian.PutUint16(out[:2], uint16(len(raw)))
	copy(out[2:], raw)
	return out, nil
}

// BuildConnect builds an MQTT 3.1.1 CONNECT packet (clean session).
func BuildConnect(clientID string, keepalive int) ([]byte, error) {
	if keepalive < 0 || keepalive > 65535 {
		return nil, fmt.Errorf("%w: keepalive out of range", ErrMQTT)
	}
	idField, err := utf8Field(clientID)
	if err != nil {
		return nil, err
	}
	body := make([]byte, 0, 10+len(idField))
	body = append(body, 0x00, 0x04, 'M', 'Q', 'T', 'T') // protocol name
	body = append(body, 0x04)                           // level 3.1.1
	body = append(body, 0x02)                           // clean session
	var kb [2]byte
	binary.BigEndian.PutUint16(kb[:], uint16(keepalive))
	body = append(body, kb[:]...)
	body = append(body, idField...)
	return wrapMQTT(mqttConnect, body)
}

func wrapMQTT(typeFlags byte, body []byte) ([]byte, error) {
	vl, err := EncodeVarint(len(body))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 1+len(vl)+len(body))
	out[0] = typeFlags
	copy(out[1:], vl)
	copy(out[1+len(vl):], body)
	return out, nil
}

// ParseConnack returns the MQTT return code (0 = accepted).
func ParseConnack(data []byte) (int, error) {
	if len(data) < 4 || data[0] != mqttConnack {
		return 0, fmt.Errorf("%w: not a CONNACK", ErrMQTT)
	}
	remaining, consumed, err := DecodeVarint(data, 1)
	if err != nil {
		return 0, err
	}
	if remaining < 2 || 1+consumed+2 > len(data) {
		return 0, fmt.Errorf("%w: truncated CONNACK", ErrMQTT)
	}
	return int(data[2+consumed]), nil
}

// BuildSubscribe builds an MQTT SUBSCRIBE (QoS bit set on fixed header).
func BuildSubscribe(packetID int, topics []string, qos int) ([]byte, error) {
	body := make([]byte, 2)
	binary.BigEndian.PutUint16(body, uint16(packetID&0xFFFF))
	for _, topic := range topics {
		field, err := utf8Field(topic)
		if err != nil {
			return nil, err
		}
		body = append(body, field...)
		body = append(body, byte(qos&0x03))
	}
	return wrapMQTT(mqttSubscribe|0x02, body)
}

// ParseSuback returns (packetID, returnCodes).
func ParseSuback(data []byte) (int, []int, error) {
	if len(data) < 5 || data[0] != mqttSuback {
		return 0, nil, fmt.Errorf("%w: not a SUBACK", ErrMQTT)
	}
	remaining, consumed, err := DecodeVarint(data, 1)
	if err != nil {
		return 0, nil, err
	}
	body := data[1+consumed:]
	if len(body) < 3 || len(body) != remaining {
		return 0, nil, fmt.Errorf("%w: truncated SUBACK", ErrMQTT)
	}
	packetID := int(binary.BigEndian.Uint16(body[:2]))
	codes := make([]int, len(body)-2)
	for i, c := range body[2:] {
		codes[i] = int(c)
	}
	return packetID, codes, nil
}

// BuildPublish builds an MQTT PUBLISH. qos 1 includes a packet id.
func BuildPublish(packetID int, topic string, payload []byte, qos int) ([]byte, error) {
	if len(payload) > MaxRecord {
		return nil, fmt.Errorf("%w: publish payload too large", ErrMQTT)
	}
	field, err := utf8Field(topic)
	if err != nil {
		return nil, err
	}
	body := append([]byte{}, field...)
	if qos > 0 {
		var id [2]byte
		binary.BigEndian.PutUint16(id[:], uint16(packetID&0xFFFF))
		body = append(body, id[:]...)
	}
	body = append(body, payload...)
	flags := byte(0x00)
	if qos == 1 {
		flags = 0x02
	}
	return wrapMQTT(mqttPublish|flags, body)
}

// MqttMessage is one decoded PUBLISH.
type MqttMessage struct {
	Topic    string
	Payload  []byte
	QoS      int
	PacketID int
}

// ParsePublish decodes one PUBLISH packet.
func ParsePublish(data []byte) (MqttMessage, error) {
	var zero MqttMessage
	if len(data) < 2 || data[0]&0xF0 != mqttPublish {
		return zero, fmt.Errorf("%w: not a PUBLISH", ErrMQTT)
	}
	remaining, consumed, err := DecodeVarint(data, 1)
	if err != nil {
		return zero, err
	}
	body := data[1+consumed:]
	if len(body) != remaining {
		return zero, fmt.Errorf("%w: truncated PUBLISH", ErrMQTT)
	}
	qos := int((data[0] >> 1) & 0x03)
	if qos == 3 {
		return zero, fmt.Errorf("%w: invalid PUBLISH QoS", ErrMQTT)
	}
	if len(body) < 2 {
		return zero, fmt.Errorf("%w: truncated PUBLISH topic", ErrMQTT)
	}
	tlen := int(binary.BigEndian.Uint16(body[:2]))
	if 2+tlen > len(body) {
		return zero, fmt.Errorf("%w: truncated PUBLISH topic", ErrMQTT)
	}
	topic := string(body[2 : 2+tlen])
	offset := 2 + tlen
	packetID := 0
	if qos > 0 {
		if offset+2 > len(body) {
			return zero, fmt.Errorf("%w: truncated PUBLISH id", ErrMQTT)
		}
		packetID = int(binary.BigEndian.Uint16(body[offset : offset+2]))
		offset += 2
	}
	payload := append([]byte{}, body[offset:]...)
	return MqttMessage{Topic: topic, Payload: payload, QoS: qos, PacketID: packetID}, nil
}

// BuildPuback builds an MQTT PUBACK.
func BuildPuback(packetID int) []byte {
	out := []byte{mqttPuback, 0x02, 0, 0}
	binary.BigEndian.PutUint16(out[2:], uint16(packetID&0xFFFF))
	return out
}

// PingReqPacket / PingRespPacket / DisconnectPacket are fixed MQTT control packets.
func PingReqPacket() []byte    { return append([]byte{}, pingReqPacket...) }
func PingRespPacket() []byte   { return append([]byte{}, pingRespPacket...) }
func DisconnectPacket() []byte { return append([]byte{}, disconnectPacket...) }

// RDVTopic is one direction's topic: remedy/<sid-hex>/<side>.
func RDVTopic(sid []byte, side string) (string, error) {
	if len(sid) != SessionIDLen {
		return "", fmt.Errorf("session id must be 16 bytes")
	}
	if side != "pc" && side != "phone" {
		return "", fmt.Errorf("rdv side must be 'pc' or 'phone'")
	}
	return "remedy/" + hex.EncodeToString(sid) + "/" + side, nil
}

// RDVQRValue is the semicolon-separated host:port list for the pairing QR rdv= line.
func RDVQRValue() string {
	return RDVQRValueOf(nil)
}

// RDVQRValueOf is RDVQRValue for the owner's brokers; empty means the public list.
func RDVQRValueOf(eps []RDVEndpoint) string {
	if len(eps) == 0 {
		eps = DefaultPunchBrokers()
	}
	parts := make([]string, 0, len(eps))
	for _, ep := range eps {
		parts = append(parts, fmt.Sprintf("%s:%d", ep.Host, ep.Port))
	}
	return strings.Join(parts, ";")
}

// ParseRDVBrokers reads connect_rdv_brokers ("host:port;host:port"). Empty or
// unreadable gives nil, which means the public list.
func ParseRDVBrokers(value string) []RDVEndpoint {
	eps, err := ParseRDVEndpoints(value)
	if err != nil {
		return nil
	}
	out := make([]RDVEndpoint, 0, len(eps))
	for _, ep := range eps {
		out = append(out, RDVEndpoint{Host: ep.Host, Port: ep.Port})
	}
	return out
}

// ParseSTUNServers reads connect_stun_servers: "host:port;host:port", or
// "none" to never ask a STUN server. Empty gives nil, which means the defaults.
func ParseSTUNServers(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if strings.EqualFold(value, "none") {
		return []string{}
	}
	var out []string
	for _, s := range strings.FieldsFunc(value, func(r rune) bool { return r == ';' || r == ',' }) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// ParseRDVEndpoints parses the QR rdv= value (fail closed if empty after filtering).
func ParseRDVEndpoints(value string) ([]struct {
	Host string
	Port int
}, error) {
	var out []struct {
		Host string
		Port int
	}
	for _, chunk := range strings.Split(value, ";") {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		host, port, err := ParseRelayEndpoint(chunk)
		if err != nil {
			continue
		}
		out = append(out, struct {
			Host string
			Port int
		}{Host: host, Port: port})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("rdv list is empty")
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// MQTT session (QoS1) + rendezvous bridge.
// ---------------------------------------------------------------------------

// MqttSession is a minimal MQTT 3.1.1 client over a TCP conn. QoS1 only.
type MqttSession struct {
	Host      string
	Port      int
	ClientID  string
	Keepalive int
	Timeout   time.Duration

	OnMessage func(topic string, payload []byte)

	mu      sync.Mutex
	conn    net.Conn
	pktID   int
	pubWait chan struct{}
	closed  bool
	readMu  sync.Mutex // serializes _readPacket during subscribe handshake
}

// NewMqttSession builds a session with a random client id when empty.
func NewMqttSession(host string, port int, timeout time.Duration) (*MqttSession, error) {
	id := make([]byte, ClientIDLen)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	return &MqttSession{
		Host:      host,
		Port:      port,
		ClientID:  hex.EncodeToString(id),
		Keepalive: KeepaliveS,
		Timeout:   timeout,
		pktID:     1,
	}, nil
}

// Connect dials the broker and completes CONNECT/CONNACK.
func (s *MqttSession) Connect(ctx context.Context) error {
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	d := net.Dialer{Timeout: s.Timeout}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.conn = conn
	s.closed = false
	s.mu.Unlock()

	pkt, err := BuildConnect(s.ClientID, s.Keepalive)
	if err != nil {
		s.Close()
		return err
	}
	if err := s.writeAll(pkt); err != nil {
		s.Close()
		return err
	}
	_ = conn.SetReadDeadline(time.Now().Add(s.Timeout))
	resp := make([]byte, 4)
	if _, err := io.ReadFull(conn, resp); err != nil {
		s.Close()
		return err
	}
	_ = conn.SetReadDeadline(time.Time{})
	code, err := ParseConnack(resp)
	if err != nil {
		s.Close()
		return err
	}
	if code != 0 {
		s.Close()
		return fmt.Errorf("%w: MQTT broker refused (%d)", ErrMQTT, code)
	}
	return nil
}

// Subscribe issues SUBSCRIBE and waits for SUBACK (draining intervening PUBLISH).
func (s *MqttSession) Subscribe(ctx context.Context, topics []string, qos int) error {
	packetID := s.nextID()
	pkt, err := BuildSubscribe(packetID, topics, qos)
	if err != nil {
		return err
	}
	if err := s.writeAll(pkt); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		msg, err := s.readPacket(ctx)
		if err != nil {
			return err
		}
		if msg == nil {
			return fmt.Errorf("%w: MQTT stream closed during SUBSCRIBE", ErrMQTT)
		}
		if msg[0] == mqttSuback {
			_, codes, err := ParseSuback(msg)
			if err != nil {
				return err
			}
			for _, c := range codes {
				if c == 0x80 {
					return fmt.Errorf("%w: MQTT broker refused subscription", ErrMQTT)
				}
			}
			return nil
		}
		if msg[0]&0xF0 == mqttPublish {
			if err := s.handleInboundPublish(msg); err != nil {
				return err
			}
		}
	}
}

// Publish sends a PUBLISH and, for QoS>0, waits for PUBACK.
func (s *MqttSession) Publish(ctx context.Context, topic string, payload []byte, qos int) error {
	packetID := 0
	var waiter chan struct{}
	if qos > 0 {
		packetID = s.nextID()
		waiter = make(chan struct{}, 1)
		s.mu.Lock()
		s.pubWait = waiter
		s.mu.Unlock()
	}
	pkt, err := BuildPublish(packetID, topic, payload, qos)
	if err != nil {
		return err
	}
	if err := s.writeAll(pkt); err != nil {
		return err
	}
	if waiter == nil {
		return nil
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	select {
	case <-waiter:
		return nil
	case <-timer.C:
		return fmt.Errorf("%w: PUBACK timeout", ErrMQTT)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ReaderLoop consumes inbound packets until closed.
func (s *MqttSession) ReaderLoop(ctx context.Context) {
	defer contained("the rendezvous link", nil)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		msg, err := s.readPacket(ctx)
		if err != nil || msg == nil {
			return
		}
		if msg[0] == mqttPuback {
			s.mu.Lock()
			w := s.pubWait
			s.pubWait = nil
			s.mu.Unlock()
			if w != nil {
				select {
				case w <- struct{}{}:
				default:
				}
			}
		} else if msg[0]&0xF0 == mqttPublish {
			_ = s.handleInboundPublish(msg)
		}
	}
}

// PingLoop sends PINGREQ every PingEveryS while open.
func (s *MqttSession) PingLoop(ctx context.Context) {
	t := time.NewTicker(PingEveryS)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.mu.Lock()
			closed := s.closed
			conn := s.conn
			s.mu.Unlock()
			if closed || conn == nil {
				return
			}
			_ = s.writeAll(pingReqPacket)
		}
	}
}

// Close sends DISCONNECT and closes the conn.
func (s *MqttSession) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.conn != nil {
		_, _ = s.conn.Write(disconnectPacket)
		_ = s.conn.Close()
		s.conn = nil
	}
	if s.pubWait != nil {
		select {
		case s.pubWait <- struct{}{}:
		default:
		}
		s.pubWait = nil
	}
}

func (s *MqttSession) handleInboundPublish(msg []byte) error {
	parsed, err := ParsePublish(msg)
	if err != nil {
		return err
	}
	if parsed.QoS > 0 {
		if err := s.writeAll(BuildPuback(parsed.PacketID)); err != nil {
			return err
		}
	}
	handler := s.OnMessage
	if handler != nil && parsed.Topic != "" {
		handler(parsed.Topic, parsed.Payload)
	}
	return nil
}

func (s *MqttSession) writeAll(pkt []byte) error {
	s.mu.Lock()
	conn := s.conn
	closed := s.closed
	s.mu.Unlock()
	if closed || conn == nil {
		return fmt.Errorf("%w: MQTT session not connected", ErrMQTT)
	}
	_, err := conn.Write(pkt)
	return err
}

func (s *MqttSession) nextID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pktID = (s.pktID % 0xFFFF) + 1
	return s.pktID
}

// maxMQTTPacket bounds one incoming MQTT packet: a record plus topic and headers.
const maxMQTTPacket = MaxRecord + 1024

func (s *MqttSession) readPacket(ctx context.Context) ([]byte, error) {
	s.readMu.Lock()
	defer s.readMu.Unlock()

	s.mu.Lock()
	conn := s.conn
	s.mu.Unlock()
	if conn == nil {
		return nil, nil
	}

	deadline := time.Now().Add(s.Timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	_ = conn.SetReadDeadline(deadline)

	first := make([]byte, 1)
	if _, err := io.ReadFull(conn, first); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, nil
		}
		return nil, err
	}
	typeFlags := first[0]
	varint := make([]byte, 0, 4)
	multiplier := 1
	value := 0
	for {
		b := make([]byte, 1)
		if _, err := io.ReadFull(conn, b); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, nil
			}
			return nil, err
		}
		varint = append(varint, b[0])
		value += int(b[0]&0x7F) * multiplier
		if b[0]&0x80 == 0 {
			break
		}
		if multiplier > 128*128*128 {
			return nil, fmt.Errorf("%w: MQTT varint too long", ErrMQTT)
		}
		multiplier *= 128
	}
	// Remedy only ever exchanges records up to MaxRecord over the broker.
	// A larger declared length is junk or hostile; refusing it avoids a
	// broker-controlled allocation of up to 256 MiB per packet.
	if value > maxMQTTPacket {
		return nil, fmt.Errorf("%w: MQTT packet of %d bytes exceeds %d", ErrMQTT, value, maxMQTTPacket)
	}
	body := []byte{}
	if value > 0 {
		body = make([]byte, value)
		if _, err := io.ReadFull(conn, body); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, nil
			}
			return nil, err
		}
	}
	_ = conn.SetReadDeadline(time.Time{})
	out := make([]byte, 1+len(varint)+len(body))
	out[0] = typeFlags
	copy(out[1:], varint)
	copy(out[1+len(varint):], body)
	return out, nil
}

// RendezvousSession bridges one MQTT rendezvous to a u32be-framed record stream.
type RendezvousSession struct {
	MQTT     *MqttSession
	SID      []byte
	Role     string
	OutTopic string
	InTopic  string
	Timeout  time.Duration

	mu        sync.Mutex
	closeOnce sync.Once
	local     net.Conn // handed to Connect handler
	peer      net.Conn // MQTT pump side
	loopCtx   context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
}

// NewRendezvousSession builds a PC or phone side rendezvous over mqtt.
func NewRendezvousSession(mqtt *MqttSession, sid []byte, role string, timeout time.Duration) (*RendezvousSession, error) {
	if role != "pc" && role != "phone" {
		return nil, fmt.Errorf("role must be 'pc' or 'phone'")
	}
	outSide := role
	inSide := "phone"
	if role == "phone" {
		inSide = "pc"
	}
	outTopic, err := RDVTopic(sid, outSide)
	if err != nil {
		return nil, err
	}
	inTopic, err := RDVTopic(sid, inSide)
	if err != nil {
		return nil, err
	}
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	sidCopy := append([]byte{}, sid...)
	return &RendezvousSession{
		MQTT:     mqtt,
		SID:      sidCopy,
		Role:     role,
		OutTopic: outTopic,
		InTopic:  inTopic,
		Timeout:  timeout,
	}, nil
}

// Open subscribes, starts pumps, and returns the local end of the record pipe.
func (r *RendezvousSession) Open(ctx context.Context) (net.Conn, error) {
	r.MQTT.OnMessage = r.onMessage
	subCtx, cancel := context.WithTimeout(ctx, r.Timeout)
	err := r.MQTT.Subscribe(subCtx, []string{r.InTopic}, 1)
	cancel()
	if err != nil {
		return nil, err
	}
	// ReaderLoop gives up on a read that outlasts Timeout, and an idle
	// rendezvous only sees PINGRESP every PingEveryS. Keep the read window
	// above two pings so a quiet subscription stays up.
	r.MQTT.Timeout = 2*PingEveryS + 5*time.Second

	loopCtx, loopCancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.loopCtx = loopCtx
	r.cancel = loopCancel
	r.mu.Unlock()

	r.wg.Add(2)
	go func() {
		defer r.wg.Done()
		// A dead broker link must end the rendezvous so the dial loop
		// redials, instead of leaving the handshake on a deaf pipe.
		defer r.Close()
		r.MQTT.ReaderLoop(loopCtx)
	}()
	go func() {
		defer r.wg.Done()
		r.MQTT.PingLoop(loopCtx)
	}()
	return r.armPipe(), nil
}

// Rearm drops the current record pipe and hands back a fresh one on the same
// broker subscription.
//
// Anyone can publish to a public-broker topic, so a refused Noise handshake is
// not evidence that the rendezvous is broken — it is evidence that somebody
// spoke who could not prove they were the paired phone. Re-arming costs
// nothing, where tearing the rendezvous down and redialling hands a spammer a
// cheap way to keep the paired phone off the machine.
func (r *RendezvousSession) Rearm() (net.Conn, error) {
	r.mu.Lock()
	ctx := r.loopCtx
	r.mu.Unlock()
	if ctx == nil {
		return nil, fmt.Errorf("%w: rendezvous is not open", ErrMQTT)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.armPipe(), nil
}

// armPipe replaces the record pipe and starts the outbound pump for it.
func (r *RendezvousSession) armPipe() net.Conn {
	a, b := net.Pipe()
	r.mu.Lock()
	if r.local != nil {
		_ = r.local.Close()
	}
	if r.peer != nil {
		_ = r.peer.Close()
	}
	r.local = a
	r.peer = b
	ctx := r.loopCtx
	r.mu.Unlock()

	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.pumpOut(ctx, b)
	}()
	return a
}

func (r *RendezvousSession) onMessage(topic string, payload []byte) {
	if topic != r.InTopic {
		return
	}
	r.mu.Lock()
	peer := r.peer
	r.mu.Unlock()
	if peer == nil || len(payload) > MaxRecord {
		return
	}
	frame := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(frame[:4], uint32(len(payload)))
	copy(frame[4:], payload)
	_, _ = peer.Write(frame)
}

// pumpOut publishes records written to one pipe generation. It closes only
// that pipe when it ends, so a re-armed rendezvous keeps its broker session.
func (r *RendezvousSession) pumpOut(ctx context.Context, peer net.Conn) {
	if peer == nil || ctx == nil {
		return
	}
	defer func() { _ = peer.Close() }()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		header := make([]byte, 4)
		if _, err := io.ReadFull(peer, header); err != nil {
			return
		}
		length := binary.BigEndian.Uint32(header)
		if length > MaxRecord {
			return
		}
		payload := make([]byte, length)
		if length > 0 {
			if _, err := io.ReadFull(peer, payload); err != nil {
				return
			}
		}
		if err := r.MQTT.Publish(ctx, r.OutTopic, payload, 1); err != nil {
			return
		}
	}
}

// Close tears down the pipe, MQTT session, and background loops.
func (r *RendezvousSession) Close() {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		if r.cancel != nil {
			r.cancel()
			r.cancel = nil
		}
		if r.local != nil {
			_ = r.local.Close()
			r.local = nil
		}
		if r.peer != nil {
			_ = r.peer.Close()
			r.peer = nil
		}
		r.mu.Unlock()
		r.MQTT.Close()
	})
}

// CloseWait closes and waits for background pumps (test helper).
func (r *RendezvousSession) CloseWait() {
	r.Close()
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
}

// serveRendezvous runs handshakes on one open rendezvous until the budget of
// refused handshakes is spent, the rendezvous dies, or the context ends.
func serveRendezvous(ctx context.Context, session *RendezvousSession, conn net.Conn, run func(context.Context, net.Conn) error) {
	bad := 0
	for {
		err := run(ctx, conn)
		_ = conn.Close()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			bad = 0
		} else {
			bad++
			if bad >= MaxBadHandshakes {
				log.Printf("connect: rendezvous %s gave up after %d refused handshakes "+
					"(public broker topics are open to anyone; the paired phone will redial)",
					shortSID(session.SID), bad)
				return
			}
		}
		next, rerr := session.Rearm()
		if rerr != nil {
			return
		}
		conn = next
	}
}

// shortSID is a log-safe prefix of a rendezvous id.
func shortSID(sid []byte) string {
	full := hex.EncodeToString(sid)
	if len(full) > 8 {
		return full[:8]
	}
	return full
}

// RDVEndpoint is one public MQTT broker the PC/phone can meet on.
type RDVEndpoint struct {
	Host string
	Port int
}

// MaxBadHandshakes is how many refused handshakes one public-broker
// rendezvous absorbs before it gives that broker up and backs off.
const MaxBadHandshakes = 5

// RDVSupervisorOpts configures the public-broker rendezvous dialer.
type RDVSupervisorOpts struct {
	Home    string
	Handler RelayConnHandler
	// Session, when set, runs one rendezvous connection and reports whether
	// it authenticated. Errors are budgeted (MaxBadHandshakes) instead of
	// costing a broker reconnect. Takes precedence over Handler.
	Session     func(ctx context.Context, conn net.Conn) error
	Endpoints   []RDVEndpoint // empty → PublicRDVEndpoints
	Interval    time.Duration // refresh wanted SIDs; default 1s
	OpenTimeout time.Duration // MQTT+subscribe budget per broker; default 8s
	Enabled     bool          // false → immediate return (connect_rdv_enabled off)
	// Now overrides the clock used for session-id rotation (tests).
	Now func() time.Time
}

// RunRDVSupervisor keeps one public-broker rendezvous waiter per active sid.
// Matches Python _rdv_supervisor: try brokers in order, reconnect with backoff,
// skip while paused, retire SIDs that leave the wanted set.
func RunRDVSupervisor(ctx context.Context, opts RDVSupervisorOpts) error {
	if !opts.Enabled {
		return nil
	}
	if opts.Handler == nil && opts.Session == nil {
		return fmt.Errorf("%w: rdv supervisor needs a handler", ErrMQTT)
	}
	run := opts.Session
	if run == nil {
		handler := opts.Handler
		run = func(ctx context.Context, conn net.Conn) error {
			handler(ctx, conn)
			return nil
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	endpoints := opts.Endpoints
	if len(endpoints) == 0 {
		endpoints = make([]RDVEndpoint, len(PublicRDVEndpoints))
		for i, e := range PublicRDVEndpoints {
			endpoints[i] = RDVEndpoint{Host: e.Host, Port: e.Port}
		}
	}
	interval := opts.Interval
	if interval <= 0 {
		interval = time.Second
	}
	openTimeout := opts.OpenTimeout
	if openTimeout <= 0 {
		openTimeout = 8 * time.Second
	}

	type liveDial struct {
		cancel context.CancelFunc
		done   <-chan struct{}
	}
	live := map[string]liveDial{}
	defer func() {
		for _, d := range live {
			d.cancel()
		}
		for _, d := range live {
			<-d.done
		}
	}()

	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		wanted, err := RendezvousSIDsRDV(opts.Home, now())
		if err != nil {
			return err
		}
		wantKeys := map[string][]byte{}
		for _, sid := range wanted {
			if len(sid) == SessionIDLen {
				wantKeys[string(sid)] = sid
			}
		}
		for key, d := range live {
			if _, ok := wantKeys[key]; !ok {
				d.cancel()
				<-d.done
				delete(live, key)
			}
		}
		for key, sid := range wantKeys {
			if _, ok := live[key]; ok {
				continue
			}
			sidCopy := append([]byte(nil), sid...)
			dctx, cancel := context.WithCancel(ctx)
			done := make(chan struct{})
			live[key] = liveDial{cancel: cancel, done: done}
			eps := append([]RDVEndpoint(nil), endpoints...)
			go func() {
				defer close(done)
				runRDVDialLoop(dctx, opts.Home, sidCopy, eps, openTimeout, run)
			}()
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}

func runRDVDialLoop(ctx context.Context, home string, sid []byte, endpoints []RDVEndpoint, openTimeout time.Duration, run func(context.Context, net.Conn) error) {
	backoff := time.Second
	for {
		if IsPaused(home) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}
		connected := false
		for _, ep := range endpoints {
			select {
			case <-ctx.Done():
				return
			default:
			}
			mqtt, err := NewMqttSession(ep.Host, ep.Port, openTimeout)
			if err != nil {
				continue
			}
			octx, cancel := context.WithTimeout(ctx, openTimeout)
			err = mqtt.Connect(octx)
			cancel()
			if err != nil {
				mqtt.Close()
				continue
			}
			session, err := NewRendezvousSession(mqtt, sid, "pc", openTimeout)
			if err != nil {
				mqtt.Close()
				continue
			}
			// Open must use the long-lived dial ctx — a dial-timeout ctx would
			// cancel the MQTT pumps the moment Connect returns.
			conn, err := session.Open(ctx)
			if err != nil {
				session.Close()
				continue
			}
			connected = true
			backoff = time.Second
			serveRendezvous(ctx, session, conn, run)
			session.CloseWait()
			break
		}
		// Always pause before another broker dial. After MaxBadHandshakes
		// the session ends and a tight loop would open hundreds of MQTT
		// connections per second on a public broker.
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if !connected {
			backoff = backoff + backoff/2
			if backoff > 15*time.Second {
				backoff = 15 * time.Second
			}
		}
	}
}
