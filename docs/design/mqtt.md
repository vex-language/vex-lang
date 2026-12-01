# MQTT

V-805 asks for an MQTT client with TLS, automatic reconnects and a stream of messages, so a Vex program on a board can publish sensor readings and react to commands. This note records where it lives, what it builds on, and its API. It was built on 2026-12-01; [MQTT](../SYNTAX.md#mqtt) in the syntax reference is the user's guide.

## What it builds on

MQTT runs over a TCP connection, usually with TLS on port 8883. `vex:net` (V-608) provides both: `net.connect` and `net.connectTls` give a `Socket` whose `read`, `readExactly` and `write` wait on the event loop, with a `NetError` enum for failures, and TLS through each system's own stack and trust store, with a `caFile` for a private broker's CA. Client certificates, which some brokers ask for, aren't in `vex:net` yet, so the client doesn't offer them either. See [Networking](../SYNTAX.md#networking).

## Where the client lives

A standard library module, `vex:mqtt`, written in Vex on top of `vex:net` (`compiler/modules/std/mqtt/mqtt.vx`). The package registry is a later phase, and an IoT runtime is expected to talk MQTT out of the box. If the registry later hosts first-party packages, the module can move to one with the same API.

## API

```swift
import "vex:mqtt"
import "vex:os"

async fn main() throws {
    let client = mqtt.Client(
        host: "broker.local",
        port: 8883,
        tls: true,
        clientId: "kitchen-sensor",
        username: "sensor",
        password: os.env("MQTT_PASSWORD"),
        keepAlive: 30,                       // seconds between pings
        cleanSession: false,
        will: mqtt.Message(topic: "kitchen/online", payload: "false".toBytes(), qos: 1, retain: true),
    )
    try await client.connect()
    try await client.subscribe("kitchen/commands/#", qos: 1)
    try await client.publish("kitchen/online", "true".toBytes(), qos: 1, retain: true)

    for await m in client.messages {         // Stream<mqtt.Message>
        println("{m.topic}: {m.payload.decodeUtf8() ?? ""}")
        if m.topic == "kitchen/commands/stop" {
            break
        }
    }
    await client.disconnect()
}
```

- `Message` holds `topic: string`, `payload: Bytes`, `qos: int`, `retain: bool` and, for received messages, `duplicate: bool`. It is a struct, so `messages` gives the topic and payload by name rather than as a pair.
- `publish` with QoS 0 returns once the packet is written; with QoS 1 it returns when the broker's PUBACK arrives, and with QoS 2 when PUBCOMP does, after PUBREC and PUBREL. Both resend after a reconnect until then: the PUBLISH with the DUP flag, or the PUBREL once PUBREC came. QoS 2 was first left out, but costs only one more state per message.
- `subscribe` returns the QoS the broker granted, and throws when it refuses. `unsubscribe` mirrors it.
- `messages` is a `Stream<Message>` with one reader, as streams have. Received QoS 1 and 2 messages are acknowledged when the reader takes them, so a program that stops first gets them again from a broker that keeps its session. Received QoS 2 packet ids are remembered until PUBREL, so a message the broker sends again is given once.
- `status` is a `Stream<mqtt.Status>` of `connected`, `reconnecting(attempt:, error:)` and `disconnected`, for a status light or a log.
- Errors are an `mqtt.MqttError` enum, named like `NetError` since `Error` is the built-in type: `refused(code:)` for CONNACK refusals (bad credentials, unknown client id), `rejected(filter:)` for refused subscriptions, `protocol(message:)`, `invalid(reason:)` for arguments that can't be sent, `network(error:)` for the connection's own failures (`net` can't be a case beside the imported module), `timeout`, `connectionLost(reason:)` and `closed`.
- `mqtt.Packet` is public, an enum of the fourteen packets with `encode()` and `Packet.decode(bytes)`, so bridges and test brokers can reuse the codec.

## Behaviour

- **Protocol**: MQTT 3.1.1, with a `protocol: .v5` option later. Version 5 adds properties to almost every packet; the packet encoder is written so they slot in, but this version doesn't send them.
- **Keep-alive**: a timer sends PINGREQ when nothing was sent for `keepAlive` seconds, and the connection counts as lost when no PINGRESP comes within half that time.
- **Reconnects**: a lost connection is reopened with exponential backoff from 1 to 60 seconds with jitter, until `disconnect()`; `reconnect: false` turns this off. After CONNACK, the client subscribes again to every topic filter it holds (when the broker kept no session) and resends unacknowledged QoS 1 and 2 packets. `publish` during an outage waits for the connection instead of failing; `time.timeout` bounds it.
- **Packets**: the encoder and decoder are plain functions over `Bytes`, with no I/O, so they are unit-tested on their own: remaining-length varints (1 to 4 bytes, rejecting a fifth), UTF-8 strings with a 16-bit length, every fixed header flag, and malformed input from the broker, which closes the connection rather than crashing.

## Tests

- `tests/run/mqtt_packets.vx`: the encoder against the specification's byte layouts, remaining-length varints at each boundary (1 to 4 bytes, rejecting a fifth), round trips of every packet, partial input, malformed packets and topic matching.
- `tests/run/mqtt_client.vx`: clients against a small broker written in Vex in the same program, on loopback: credentials, QoS 0, 1 and 2 both ways, granted QoS, refused subscriptions, retained messages, wills when a connection is cut or the client drops it after a malformed packet, no will after DISCONNECT, keep-alive pings, a reconnect when pings go unanswered with the subscription made again, and a QoS 1 publish resent with DUP after its connection drops.
- `tests/mqtt_test.go`: TLS against a broker in the Go test with a certificate made for the test, and Mosquitto on 127.0.0.1 when it is installed; CI installs it on Ubuntu.

## Not planned

- An MQTT broker.
- MQTT-SN, unless a board needs it.
- WebSocket transport, which arrives with the HTTP client if a use appears.
