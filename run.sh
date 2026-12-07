export PATH=/usr/local/go/bin:/usr/local/node/bin:$PATH GOMAXPROCS=4 GOFLAGS=-p=2 GOTOOLCHAIN=local
exec 3>&1 1>&2
go clean -cache
G=$(cat gofiles.txt)
gofmt -l $G; gofmt -w $G
P="./audit/ ./artifact/ ./webhook/ ./diagnostics/"
if nice go build ./... && GOOS=windows nice go vet $P 2>&1 | tail -30 && nice go vet $P 2>&1 | tail -30; then echo BUILD-VET-OK
nice go test -count=1 -timeout 30m $P 2>&1 | cut -c1-1500 | head -60
echo TESTS-DONE
fi
go clean -cache
tar -cf - $G >&3
