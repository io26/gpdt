bin/gpdt: *.go web/index.html
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o $@ .

install: bin/gpdt
	install -Dm755 bin/gpdt /usr/local/bin/gpdt
	install -Dm644 gpdt.service /etc/systemd/system/gpdt.service
	systemctl daemon-reload
	systemctl enable --now gpdt

uninstall:
	-systemctl disable --now gpdt
	rm -f /usr/local/bin/gpdt /etc/systemd/system/gpdt.service

.PHONY: install uninstall
