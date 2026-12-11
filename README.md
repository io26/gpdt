# gpdt

Small daemon for the **GPD Win Mini 2025** (and other Rembrandt/Phoenix/Hawk/Strix APUs) with a web UI:

- **TDP**: sets STAPM (sustained), slow PPT, fast PPT and Tctl target through the SMU mailbox, the same way `ryzenadj` does. Limits are re-applied every 3 s because firmware (`amd_pmf`, AC plug events) resets them.
- **Fan**: firmware auto, a fixed %, or a custom temperature→% curve, driven through the kernel `gpd_fan` hwmon driver. It ramps up right away and ramps down gently (2 %/s, smoothed Tctl). On exit the fan goes back to firmware auto.
- **Battery**: charge %, charge/discharge power with a history graph, time to empty/full and health (hover), read from `/sys/class/power_supply`. Hidden on machines without a battery.

## Install

```sh
make && sudo make install     # builds, installs to /usr/local/bin, enables gpdt.service
```

This also installs a desktop entry and icon, so **gpdt** shows up in your app menu (Settings).
Launching `gpdt` opens the UI (http://127.0.0.1:8484) in your default browser. If the service isn't
running, it starts it first via `systemctl` (polkit may ask for your password).
Settings are saved to `/etc/gpdt.json`.

Flags: `-daemon` (run the background service; used by `gpdt.service`), `-listen`, `-config`,
`-reapply` (TDP re-apply interval).

## Notes

- Needs root (PCI config write + hwmon). Won't work under kernel lockdown (Secure Boot with lockdown=integrity).
- Turning the power limit off stops re-applying. Firmware limits come back after a reboot or a platform-profile change.
- The API only accepts same-origin JSON requests from localhost. If you bind to another address, anyone who can reach it can change your limits.
