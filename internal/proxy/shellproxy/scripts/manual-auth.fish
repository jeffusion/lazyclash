begin
function __lc_manual_apply
    set -l fish_trace
    set -l http_url (command sh -c @AUTH_READ@); or return
    test -n "$http_url"; or return
    if not string match -qr -- @AUTH_PATTERN@ "$http_url"
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return
    end
    set -gx http_proxy "$http_url"
    set -gx https_proxy "$http_url"
    set -gx all_proxy (string replace 'http://' 'socks5h://' -- "$http_url")
    set -gx HTTP_PROXY "$http_proxy"
    set -gx HTTPS_PROXY "$https_proxy"
    set -gx ALL_PROXY "$all_proxy"
end
__lc_manual_apply
functions -e __lc_manual_apply
end
