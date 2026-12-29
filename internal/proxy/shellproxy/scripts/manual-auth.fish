    set -l http_url (command sh -c @AUTH_READ@); or return
    test -n "$http_url"; or return
    if not string match -qr -- @AUTH_PATTERN@ "$http_url"
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return
    end
