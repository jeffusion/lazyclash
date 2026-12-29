set +ax
unset secret
saved_tty=$(stty -g </dev/tty) || exit 1
trap 'stty "$saved_tty" </dev/tty; printf "\n" >/dev/tty' 0
trap 'exit 1' HUP INT TERM
stty -echo </dev/tty || exit 1
printf 'Authenticated HTTP URL for 127.0.0.1:@PORT@ (hidden): ' >/dev/tty
IFS= read -r secret </dev/tty || exit 1
[ -n "$secret" ] || exit 0
if ! printf '%s\n' "$secret" | LC_ALL=C grep -Eq "$1"; then
    printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
    exit 1
fi
printf '%s' "$secret"
