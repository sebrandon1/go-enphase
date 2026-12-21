module github.com/sebrandon1/go-enphase/examples/ha-exporter

go 1.27.0

toolchain go1.27.5

require (
	github.com/eclipse/paho.mqtt.golang v1.5.2
	github.com/prometheus/client_golang v1.25.0
	github.com/sebrandon1/go-enphase v0.0.0
	github.com/sebrandon1/go-toolbox v0.1.4
)

replace github.com/sebrandon1/go-enphase => ../../

require (
	github.com/beorn7/perks v1.0.1 // indirect
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/gorilla/websocket v1.5.4-0.20240701034025-d67f41855da4 // indirect
	github.com/hashicorp/mdns v1.0.7 // indirect
	github.com/miekg/dns v1.1.72 // indirect
	github.com/munnerz/goautoneg v0.0.0-20191010083416-a7dc8b61c822 // indirect
	github.com/prometheus/client_model v0.6.3 // indirect
	github.com/prometheus/common v0.72.0 // indirect
	github.com/prometheus/procfs v0.22.0 // indirect
	golang.org/x/mod v0.42.0 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
	golang.org/x/tools v0.52.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)
