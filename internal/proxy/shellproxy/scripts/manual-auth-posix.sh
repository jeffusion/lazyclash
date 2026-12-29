if command -v __lc_manual_apply >/dev/null 2>&1; then
    printf '%s\n' 'Command __lc_manual_apply already exists. Environment unchanged.' >&2
else
    __lc_manual_apply() {
        unset -f __lc_manual_apply
        local __lc_options=$- __lc_int || return 1
        if [ -n "${ZSH_VERSION-}" ]; then
            emulate -L zsh
        elif [ -z "${BASH_VERSION-}" ]; then
            local -
        fi
        set +ax
        if (
            for __lc_key in http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY; do
                if [ -n "${BASH_VERSION-}" ]; then
                    __lc_decl=$(declare -p "$__lc_key" || { printf -v "$__lc_key" '%s' '' && declare -p "$__lc_key"; }) || exit 1
                    case $__lc_decl in 'declare -- '*|'declare -x '*) ;; *) exit 1 ;; esac
                elif [ -n "${ZSH_VERSION-}" ]; then
                    case ${parameters[$__lc_key]-scalar} in scalar|scalar-export) ;; *) exit 1 ;; esac
                fi
                unset "$__lc_key" || exit 1
            done
        ) 2>/dev/null; then
            if [ -n "${BASH_VERSION-}" ]; then
                __lc_int=$(builtin trap -p INT)
                builtin trap ':' INT
            fi
            set -- "$(@AUTH_READ@)"
            if [ -n "${BASH_VERSION-}" ]; then builtin eval "${__lc_int:-trap - INT}"; fi
            if [ -n "$1" ]; then
                export http_proxy="$1" https_proxy="$1" all_proxy="socks5h://${1#http://}"
                export HTTP_PROXY="$1" HTTPS_PROXY="$1" ALL_PROXY="$all_proxy"
            fi
        else
            printf '%s\n' 'Read-only or unsupported proxy variables. Environment unchanged.' >&2
        fi
        case $__lc_options in *a*) set -a ;; esac
        case $__lc_options in *x*) set -x ;; esac
    }
    __lc_manual_apply
fi
