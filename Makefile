PREFIX ?= /usr/local
SHARE  := /usr/share

bin/gpdt: *.go web/index.html gpdt.svg
	CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o $@ .

install: bin/gpdt
	install -Dm755 bin/gpdt $(PREFIX)/bin/gpdt
	install -Dm644 gpdt.service /etc/systemd/system/gpdt.service
	install -Dm644 gpdt.desktop $(SHARE)/applications/gpdt.desktop
	install -Dm644 gpdt.svg $(SHARE)/icons/hicolor/scalable/apps/gpdt.svg
	-gtk-update-icon-cache -q $(SHARE)/icons/hicolor
	-update-desktop-database -q $(SHARE)/applications
	systemctl daemon-reload
	systemctl enable --now gpdt
	systemctl restart gpdt

uninstall:
	-systemctl disable --now gpdt
	rm -f $(PREFIX)/bin/gpdt /etc/systemd/system/gpdt.service \
		$(SHARE)/applications/gpdt.desktop $(SHARE)/icons/hicolor/scalable/apps/gpdt.svg

.PHONY: install uninstall
