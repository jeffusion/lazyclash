{
__lc_manual_apply() {
    local __lc_http __lc_socks remaining item bypass
@ATTRIBUTES@
    (unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY no_proxy NO_PROXY) 2>/dev/null || {
        printf '%s\n' 'Read-only proxy variables. Environment unchanged.' >&2
        return 1
    }
@PROXY_SETUP@
    __lc_socks="socks5h://${__lc_http#http://}"
@BYPASS_ORIGINAL@
    remaining=$(printf '%s' "$remaining" | tr '\r\n' ',,')
    remaining="$remaining,@BYPASS@,"
    bypass=''
    while [ -n "$remaining" ]; do
        item=${remaining%%,*}; remaining=${remaining#*,}
        item=${item#"${item%%[![:space:]]*}"}
        item=${item%"${item##*[![:space:]]}"}
        case $item in '') continue ;; '*') bypass='*'; break ;; esac
        case ,$bypass, in *,"$item",*) ;; *) bypass=${bypass:+"$bypass,"}$item ;; esac
    done
    export http_proxy="$__lc_http" https_proxy="$__lc_http" all_proxy="$__lc_socks"
    export HTTP_PROXY="$__lc_http" HTTPS_PROXY="$__lc_http" ALL_PROXY="$__lc_socks"
@BYPASS_EXPORT@
}
case $- in
    *x*a*|*a*x*) set +ax; __lc_manual_apply; set -ax ;;
    *x*) set +x; __lc_manual_apply; set -x ;;
    *a*) set +a; __lc_manual_apply; set -a ;;
    *) __lc_manual_apply ;;
esac
unset -f __lc_manual_apply
}
