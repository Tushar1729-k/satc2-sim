.PHONY: run server satellite web build clean docker

# Start all three processes (server, satellite, web dev server)
run:
	@echo "Starting satc2-sim (Ctrl+C to stop all)..."
	@trap 'kill 0' EXIT; \
		$(MAKE) -s server & \
		sleep 1; \
		$(MAKE) -s satellite & \
		$(MAKE) -s web & \
		wait

server:
	go run ./server

satellite:
	go run ./satellite

web:
	cd web && npm run dev

build:
	go build -mod=vendor ./server
	go build -mod=vendor ./satellite
	cd web && npm run build

clean:
	rm -rf bin/server bin/satellite web/dist

docker:
	docker compose up --build
