#!/usr/bin/env bash
# Load every CPU thread to 100% and print temp / package power / fan once a second.
# Usage: ./stress.sh [seconds] [threads]   (defaults: until Ctrl-C, all threads)
set -u

dur=${1:-0}
threads=${2:-$(nproc)}

hw() { # hwmon dir by name
	for d in /sys/class/hwmon/hwmon*; do
		[[ $(<"$d/name") == "$1" ]] && { echo "$d"; return; }
	done
}
cpu=$(hw k10temp) gpu=$(hw amdgpu) fan=$(hw gpdfan)

pids=()
cleanup() {
	kill "${pids[@]}" 2>/dev/null
	wait 2>/dev/null
	printf '\nstopped\n'
	exit 0
}
trap cleanup INT TERM EXIT

if command -v stress-ng >/dev/null; then
	stress-ng --cpu "$threads" --cpu-method matrixprod --quiet &
	pids+=($!)
else
	for ((i = 0; i < threads; i++)); do
		(while :; do :; done) &
		pids+=($!)
	done
fi

echo "loading $threads threads${dur:+ for ${dur}s} (Ctrl-C to stop)"
start=$SECONDS
rapl=/sys/class/powercap/intel-rapl:0/energy_uj
e0=$(cat $rapl 2>/dev/null)
while ((dur == 0 || SECONDS - start < dur)); do
	t=$(($(<"$cpu/temp1_input") / 1000))
	w=$(awk '{printf "%.1f", $1/1e6}' "$gpu/power1_input" 2>/dev/null || echo "?")
	r=$( [[ -n $fan ]] && cat "$fan/fan1_input" || echo "?")
	mhz=$(awk '/MHz/{s+=$4;n++} END{printf "%d", s/n}' /proc/cpuinfo)
	printf '\r%4ds  %3d°C  socket %5s W  cpu-pkg %5s W  %4d MHz  fan %s rpm   ' \
		$((SECONDS - start)) "$t" "$w" "${c:-n/a}" "$mhz" "$r"
	sleep 1
	if [[ -n $e0 ]]; then # RAPL (btop's number), root only
		e1=$(<"$rapl") c=$(awk -v a="$e0" -v b="$e1" 'BEGIN{printf "%.1f", (b-a)/1e6}') e0=$e1
	fi
done
