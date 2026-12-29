begin
    set -l fish_trace
    set -l http_url (@AUTH_READ@)
    if test -n "$http_url"
        set -gx http_proxy "$http_url"
        set -gx https_proxy "$http_url"
        set -gx all_proxy (string replace 'http://' 'socks5h://' -- "$http_url")
        set -gx HTTP_PROXY "$http_proxy"
        set -gx HTTPS_PROXY "$https_proxy"
        set -gx ALL_PROXY "$all_proxy"
    end
end
