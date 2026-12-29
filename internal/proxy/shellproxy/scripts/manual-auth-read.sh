saved_tty=$(stty -g </dev/tty) || exit 1
trap 'stty "$saved_tty" </dev/tty; printf "\n" >/dev/tty' 0
trap 'exit 1' HUP INT TERM
stty -echo </dev/tty || exit 1
printf 'Authenticated HTTP URL for 127.0.0.1:@PORT@ (hidden): ' >/dev/tty
IFS= read -r secret </dev/tty || exit 1
printf '%s' "$secret"
