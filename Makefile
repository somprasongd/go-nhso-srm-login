dev:
	go run ./cmd/agent/main.go

test:
	go test ./...

build-linux:
	go build -o ./bin/nhso-srm-login-agent.linux-amd64 ./cmd/agent/main.go
	tar -czvf ./bin/nhso-srm-login-agent.linux-amd64.tar.gz ./bin/nhso-srm-login-agent.linux-amd64

build-mac:
	go build -o ./bin/nhso-srm-login-agent.darwin-amd64 ./cmd/agent/main.go

build-win:
	go build -o ./bin/nhso-srm-login-agent.windows-amd64.exe ./cmd/agent/main.go
