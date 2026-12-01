# MQTT

V-805 asks for an MQTT client with TLS, automatic reconnects and a stream of messages, so a Vex program on a board can publish sensor readings and react to commands. This note records where it will live, what it needs first, and the API it will have. It is not built yet.

## What it needs first

MQTT runs over a TCP connection, usually with TLS on port 8883. `vex:net` (V-608) provides both: `net.connect` and `net.connectTls` give a `Socket` whose `read`, `readExactly` and `write` wait on the event loop, with a `NetError` enum for failures, and TLS through each system's own stack and trust store, with a `caFile` for a private broker's CA. Client certificates, which some brokers ask for, aren't in `vex:net` yet and would come with this client. See [Networking](../SYNTAX.md#networking).

## Where the client lives

A standard library module, `vex:mqtt`, written in Vex on top of `vex:net`. The package registry is a later phase, and an IoT runtime is expected to talk MQTT out of the box. If the registry later hosts first-party packages, the module can move to one with the same API.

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
- `publish` with QoS 0 returns once the packet is written; with QoS 1 it returns when the broker's PUBACK arrives, and resends with the DUP flag after a reconnect until it does. QoS 2 is left out at first: it is rarely used on boards and doubles the state kept per message.
- `subscribe` returns the QoS the broker granted, and throws when it refuses. `unsubscribe` mirrors it.
- `messages` is a `Stream<Message>` with one reader, as streams have. Received QoS 1 messages are acknowledged when the reader takes them, so a slow reader slows the broker instead of filling memory.
- `status` is a `Stream<mqtt.Status>` of `connected`, `reconnecting(attempt:, error:)` and `disconnected`, for a status light or a log.
- Errors are a `mqtt.Error` enum: `refused(code)` for CONNACK refusals (bad credentials, unknown client id), `protocol(message)`, and `net(NetError)` for the connection's own failures.

## Behaviour

- **Protocol**: MQTT 3.1.1 first, with a `protocol: .v5` option later. Version 5 adds properties to almost every packet; the packet encoder is written so they slot in, but the first version doesn't send them.
- **Keep-alive**: a timer sends PINGREQ when nothing was sent for `keepAlive` seconds, and the connection counts as lost when no PINGRESP comes within half that time.
- **Reconnects**: a lost connection is reopened with exponential backoff from 1 to 60 seconds with jitter, until `disconnect()`. After CONNACK, the client subscribes again to every topic filter it holds (when the broker kept no session) and resends unacknowledged QoS 1 publishes. `publish` during an outage waits for the connection instead of failing, up to an optional timeout.
- **Packets**: the encoder and decoder are plain functions over `Bytes`, with no I/O, so they are unit-tested on their own: remaining-length varints (1 to 4 bytes, rejecting a fifth), UTF-8 strings with a 16-bit length, every fixed header flag, and malformed input from the broker, which closes the connection rather than crashing.

## Tests

- Vex tests of the packet encoder and decoder against byte strings from the specification's examples.
- An integration test in `tests/run` against a local Mosquitto broker on 127.0.0.1, started by the Go test harness: connect with and without credentials, QoS 0 and 1 both ways, retained messages, the last will when a client's connection is cut, and a reconnect after the broker restarts, with subscriptions back in place. The test is skipped when `mosquitto` isn't installed; CI installs it on Ubuntu with `apt-get install mosquitto`, and a TLS variant uses a certificate made for the test.

## Not planned

- An MQTT broker.
- QoS 2 and MQTT-SN, unless a board needs them.
- WebSocket transport, which arrives with the HTTP client if a use appears.
