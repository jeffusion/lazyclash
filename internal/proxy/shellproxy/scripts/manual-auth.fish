    read -l -s -P 'Authenticated HTTP URL for 127.0.0.1:@PORT@ (hidden): ' http_url </dev/tty; or return
    test -n "$http_url"; or return
    if not string match -qr -- @AUTH_PATTERN@ "$http_url"
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return
    end
