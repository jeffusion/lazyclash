{
__lc_manual_update() {
    local __lc_http __lc_socks name decl
    if [ -n "${BASH_VERSION-}" ]; then
        for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY; do
            decl=$(declare -p "$name" 2>/dev/null || { printf -v "$name" '%s' '' && declare -p "$name"; } 2>/dev/null) || decl=''
            case $decl in 'declare -- '*|'declare -x '*) ;; *) printf 'Cannot update %s\n' "$name" >&2; return 1 ;; esac
        done
    elif [ -n "${ZSH_VERSION-}" ]; then
        emulate -L zsh
        for name in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY; do
            case ${parameters[$name]-scalar} in scalar|scalar-export) ;; *) printf 'Cannot update %s\n' "$name" >&2; return 1 ;; esac
        done
    fi
    (unset http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY) 2>/dev/null || {
        printf '%s\n' 'Read-only proxy variables. Environment unchanged.' >&2
        return 1
    }
    local __lc_int=''
    if [ -n "${BASH_VERSION-}" ]; then
        __lc_int=$(builtin trap -p INT)
        builtin trap ':' INT
    fi
    __lc_http=$(
@AUTH_READ@
    ) || __lc_http=''
    if [ -n "${BASH_VERSION-}" ]; then builtin eval "${__lc_int:-trap - INT}"; fi
    [ -n "$__lc_http" ] || return 0
    if ! printf '%s\n' "$__lc_http" | LC_ALL=C grep -Eq @AUTH_PATTERN@; then
        printf '%s\n' 'Invalid authenticated loopback URL; proxy variables preserved.' >&2
        return 0
    fi
    __lc_socks="socks5h://${__lc_http#http://}"
    export http_proxy="$__lc_http" https_proxy="$__lc_http" all_proxy="$__lc_socks"
    export HTTP_PROXY="$__lc_http" HTTPS_PROXY="$__lc_http" ALL_PROXY="$__lc_socks"
}
__lc_manual_run() {
    local __lc_options=$-
    if [ -n "${ZSH_VERSION-}" ]; then
        setopt localoptions
    elif [ -z "${BASH_VERSION-}" ]; then
        local -
    fi
    set +ax
    __lc_manual_update || :
    case $__lc_options in *a*) set -a ;; esac
    case $__lc_options in *x*) set -x ;; esac
}
__lc_manual_run
unset -f __lc_manual_update __lc_manual_run
}
