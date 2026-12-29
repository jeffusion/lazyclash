begin
function __lc_manual_apply
    set -l fish_trace
@PROXY_SETUP@
    set -l socks (string replace 'http://' 'socks5h://' -- "$http_url")
    set -l items
    for value in $no_proxy $NO_PROXY '@BYPASS@'
        for item in (string split -- , (string replace -ar '[\r\n]' , -- "$value"))
            set item (string trim -- "$item")
            test -n "$item"; or continue
            contains -- "$item" $items; or set -a items "$item"
        end
    end
    set -l bypass (string join , -- $items)
    contains -- '*' $items; and set bypass '*'
    set -gx http_proxy "$http_url"
    set -gx https_proxy "$http_url"
    set -gx all_proxy "$socks"
    set -gx HTTP_PROXY "$http_url"
    set -gx HTTPS_PROXY "$http_url"
    set -gx ALL_PROXY "$socks"
    set -gx no_proxy "$bypass"
    set -gx NO_PROXY "$bypass"
end
__lc_manual_apply
functions -e __lc_manual_apply
end
