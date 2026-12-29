# Shared Bash/Zsh prompt logic. The caller supplies its native array base.
__lazyclash_bypass() {
    local __lc_item __lc_rest __lc_seen=','
    __lazyclash_bypass_value=''
    __lc_rest="$__lazyclash_original,@LAZYCLASH_BYPASS@,$1,"
    __lc_rest=${__lc_rest//$'\n'/,}
    __lc_rest=${__lc_rest//$'\r'/,}
    while [ -n "$__lc_rest" ]; do
        __lc_item=${__lc_rest%%,*}; __lc_rest=${__lc_rest#*,}
        __lc_item=${__lc_item#"${__lc_item%%[![:space:]]*}"}
        __lc_item=${__lc_item%"${__lc_item##*[![:space:]]}"}
        [ -n "$__lc_item" ] || continue
        case $__lc_seen in *",$__lc_item,"*) continue ;; esac
        if [ "$__lc_item" = '*' ]; then __lazyclash_bypass_value='*'; break; fi
        __lc_seen="$__lc_seen$__lc_item,"
        __lazyclash_bypass_value="${__lazyclash_bypass_value:+$__lazyclash_bypass_value,}$__lc_item"
    done
    return 0
}

# Validate all forced writes before modifying the first variable. A passive
# update skips anything no longer exported as the scalar we last wrote.
__lazyclash_update() {
    local __lc_action=$1 __lc_address=$2 __lc_custom=$3
    local __lc_i=$4 __lc_name __lc_value __lc_bypass __lc_enabling=0
    case $__lc_action in
        on|sync) __lc_enabling=1 ;;
        release|detach) [ "$__lazyclash_applied" = 1 ] || return 0 ;;
    esac
    if [ "$__lc_action" = on ] || [ "$__lc_action" = off ] || [ "$__lazyclash_applied" = 0 ]; then
        for __lc_name in "${__lazyclash_names[@]}"; do
            case $__lc_name in no_proxy|NO_PROXY)
                [ "$__lc_enabling" = 1 ] && [ "$__lazyclash_applied" = 0 ] || continue ;;
            esac
            __lazyclash_writable "$__lc_name" || return 1
        done
    fi
    if [ "$__lc_enabling" = 1 ]; then
        if [ "$__lazyclash_applied" = 0 ]; then
            __lazyclash_snapshot || return 1
            __lazyclash_original="${no_proxy-},${NO_PROXY-}"
        fi
        __lazyclash_bypass "$__lc_custom"
        export LAZYCLASH_SHELL_BYPASS_BASE="$__lazyclash_session|$__lazyclash_original" || return 1
    fi
    for __lc_name in "${__lazyclash_names[@]}"; do
        __lc_bypass=0
        case $__lc_name in no_proxy|NO_PROXY) __lc_bypass=1 ;; esac
        if [ "$__lc_bypass" = 0 ] && { [ "$__lc_action" = on ] || [ "$__lc_action" = off ]; }; then
            : # Explicit address change, even if we never took control.
        elif [ "$__lazyclash_applied" = 1 ]; then
            if ! __lazyclash_matches "$__lc_name" "${__lazyclash_last[__lc_i]}"; then
                __lc_i=$((__lc_i+1))
                continue
            fi
        elif [ "$__lc_enabling" = 0 ]; then
            __lc_i=$((__lc_i+1))
            continue
        fi
        if [ "$__lc_enabling" = 1 ]; then
            case $__lc_name in
                all_proxy|ALL_PROXY) __lc_value="socks5h://$__lc_address" ;;
                no_proxy|NO_PROXY) __lc_value=$__lazyclash_bypass_value ;;
                *) __lc_value="http://$__lc_address" ;;
            esac
            export "$__lc_name=$__lc_value" || return 1
            __lazyclash_last[__lc_i]=$__lc_value
        elif [ "$__lc_bypass" = 1 ]; then
            __lazyclash_restore "$__lc_name" "$__lc_i" || return 1
        else
            unset "$__lc_name" || return 1
        fi
        __lc_i=$((__lc_i+1))
    done
    if [ "$__lc_enabling" = 0 ]; then
        unset LAZYCLASH_SHELL_BYPASS_BASE __lazyclash_original __lazyclash_bypass_value
        __lazyclash_last=(); __lazyclash_old_values=(); __lazyclash_old_present=(); __lazyclash_old_exported=()
    fi
    __lazyclash_applied=$__lc_enabling
}

__lazyclash_process() {
    local __lc_record='' __lc_rev __lc_action __lc_port __lc_extra __lc_detach=0
    local __lc_ev __lc_er=0 __lc_eh __lc_ep __lc_auth='' __lc_custom='' __lc_line
    [ -n "${__lazyclash_dir:-}" ] || return 0
    # A damaged off record must never become an instruction to clear the
    # environment. Read to EOF, rejecting NULs and noncanonical whitespace.
    IFS= read -r -d '' __lc_record 2>/dev/null < "$__lazyclash_dir/request" && return 0
    __lc_rev=${__lc_record#2 }; __lc_rev=${__lc_rev%% *}
    case $__lc_rev in ''|0*|*[!0-9]*) return 0 ;; esac
    [ ${#__lc_rev} -le 19 ] || return 0
    __lc_action=${__lc_record#2 "$__lc_rev" }; __lc_action=${__lc_action%% *}
    __lc_port=${__lc_record##* }; __lc_port=${__lc_port%$'\n'}
    [ "$__lc_record" = "2 $__lc_rev $__lc_action 127.0.0.1 $__lc_port"$'\n' ] || return 0
    case $__lc_action in
        sync|on)
            if [ "$__lc_action:$__lc_port" = sync:0 ]; then
                local __lc_now=${SECONDS:-}
                if [ -n "$__lc_now" ] && [ "${__lazyclash_probe_second:-}" = "${__lc_now%.*}" ]; then return 0; fi
                __lazyclash_probe_second=${__lc_now%.*}
                @LAZYCLASH_EXECUTABLE@ __shell _ready >/dev/null 2>&1 || return 0
                __lazyclash_sync
                return
            fi
            case $__lc_port in ''|0*|*[!0-9]*) return 0 ;; esac
            [ ${#__lc_port} -le 5 ] && [ "$__lc_port" -le 65535 ] || return 0
            {
                IFS=' ' read -r __lc_ev __lc_er __lc_eh __lc_ep __lc_auth __lc_extra || return 0
                while IFS= read -r __lc_line; do
                    case $__lc_line in 'bypass '*) __lc_custom=${__lc_line#bypass } ;; esac
                done
            } 2>/dev/null < "$__lazyclash_endpoint" || return 0
            [ "$__lc_ev" = 1 ] && [ "$__lc_eh" = 127.0.0.1 ] && [ -z "$__lc_extra" ] || return 0
            case $__lc_er in ''|0*|*[!0-9]*) return 0 ;; esac
            [ ${#__lc_er} -le 20 ] || return 0
            if [ -n "$__lc_auth" ]; then
                case $__lc_auth in *[!0-9a-f]*) return 0 ;; esac
                [ ${#__lc_auth} -eq 64 ] || return 0
            fi
            case $__lc_ep in ''|0*|*[!0-9]*) return 0 ;; esac
            [ ${#__lc_ep} -le 5 ] && [ "$__lc_ep" -le 65535 ] || return 0
            __lc_port=$__lc_ep ;;
        off|release|detach)
            [ "$__lc_port" = 0 ] || return 0
            if [ "$__lc_action" = detach ]; then __lc_detach=1; fi ;;
        *) return 0 ;;
    esac
    local __lc_key="$__lc_rev:$__lc_er"
    [ "$__lazyclash_revision" != "$__lc_key" ] || return 0
    # A failed receipt write must only retry the receipt. A newer endpoint
    # within the same request can only synchronize still-managed variables.
    if [ "$__lazyclash_processed" != "$__lc_key" ]; then
        local __lc_address="127.0.0.1:$__lc_port" __lc_userinfo
        if [ "$__lc_action" = on ] && [ "${__lazyclash_processed%%:*}" = "$__lc_rev" ]; then __lc_action=sync; fi
        __lazyclash_error=0
        if [ -n "$__lc_auth" ]; then
            if __lc_userinfo=$(@LAZYCLASH_EXECUTABLE@ __shell _userinfo "$__lc_port" "$__lc_auth" 2>/dev/null) && [ -n "$__lc_userinfo" ]; then
                __lc_address="$__lc_userinfo@$__lc_address"
            else
                # No variables changed. The credential source can recover
                # without the request or endpoint changing.
                __lazyclash_error=2
            fi
        fi
        if [ "$__lazyclash_error" = 0 ]; then
            if __lazyclash_update "$__lc_action" "$__lc_address" "$__lc_custom" "$1"; then
                __lazyclash_port=$__lc_port
            else
                __lazyclash_error=1
            fi
            __lazyclash_processed=$__lc_key
        fi
    fi
    # A failed rename leaves our private temporary file for the retry,
    # including in interactive shells with noclobber enabled.
    local __lc_tmp="$__lazyclash_dir/ack.$__lazyclash_pid.tmp"
    (umask 077; printf '2 %s %s %s %s %s %s %s\n' "$__lc_rev" "$__lazyclash_applied" "$__lazyclash_port" "$__lc_detach" "$__lazyclash_error" "${__lc_auth:--}" "$__lc_er" >| "$__lc_tmp" && command mv -f -- "$__lc_tmp" "$__lazyclash_dir/ack") || return 0
    __lazyclash_revision=$__lazyclash_processed
    if [ "$__lazyclash_error" = 0 ] && [ "$__lc_detach" = 1 ]; then
        unset LAZYCLASH_SHELL_SESSION
        __lazyclash_dir=''
    fi
    return 0
}
