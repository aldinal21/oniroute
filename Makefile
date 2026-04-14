.PHONY: run swagger build tidy

# Jalankan aplikasi
run:
	go run ./cmd/api

# Generate Swagger Documentation
swagger:
	swag init -g cmd/api/main.go --output docs

# Build Binary
build:
	go build -o oniroute.exe ./cmd/api

# Tidy Go modules
tidy:
	go mod tidy
