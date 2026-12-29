# Managed by lazyclash. Source this file; do not execute it.
case $- in *i*) ;; *) return 0 ;; esac
# allexport would pass the prompt functions and this session's file paths
# to every child Bash, even one that never sources its own integration.
if [[ $- == *a* ]]; then set +a; __lazyclash_reexport=1; else __lazyclash_reexport=0; fi

# Older Bash hides unassigned declarations from declare -p NAME. Probe a
# value only in the command substitution, never in the interactive shell.
__lazyclash_declaration() {
    declare -p "$1" || { printf -v "$1" '%s' '' && declare -p "$1"; }
} 2>/dev/null
__lazyclash_writable() {
    local __lc_decl __lc_flags
    __lc_decl=$(__lazyclash_declaration "$1") || return 1
    __lc_flags=${__lc_decl#declare }; __lc_flags=${__lc_flags%% *}
    case $__lc_flags in --|-x) return 0 ;; *) return 1 ;; esac
}
__lazyclash_snapshot() {
    local __lc_name __lc_decl __lc_i=0
    for __lc_name in no_proxy NO_PROXY; do
        __lazyclash_old_present[__lc_i]=${!__lc_name+x}
        __lazyclash_old_values[__lc_i]=${!__lc_name-}
        __lc_decl=$(__lazyclash_declaration "$__lc_name") || return 1
        case $__lc_decl in 'declare -x '*) __lazyclash_old_exported[__lc_i]=1 ;; *) __lazyclash_old_exported[__lc_i]=0 ;; esac
        __lc_i=$((__lc_i+1))
    done
}
__lazyclash_restore() {
    if [ "${__lazyclash_old_present[$2]}" = x ]; then
        printf -v "$1" '%s' "${__lazyclash_old_values[$2]}" || return 1
    else
        unset "$1" || return 1
    fi
    if [ "${__lazyclash_old_exported[$2]}" = 1 ]; then export "$1"; else export -n "$1"; fi
}
__lazyclash_matches() {
    local __lc_decl
    __lc_decl=$(declare -p "$1" 2>/dev/null) || return 1
    case $__lc_decl in 'declare -x '*) ;; *) return 1 ;; esac
    [ "${!1+x}" = x ] && [ "${!1-}" = "$2" ]
}

@LAZYCLASH_SYNC@
__lazyclash_sync() {
    # xtrace prints expanded arguments, including authenticated proxy URLs.
    # Request actions and bypass entries must match Go's case-sensitive rules.
    local __lc_options=$- __lc_nocase=0 __lc_result=0
    set +ax
    if shopt -q nocasematch; then shopt -u nocasematch; __lc_nocase=1; fi
    __lazyclash_process 0 || __lc_result=$?
    if [ "$__lc_nocase" = 1 ]; then shopt -s nocasematch; fi
    if [[ $__lc_options == *a* ]]; then set -a; fi
    if [[ $__lc_options == *x* ]]; then set -x; fi
    return "$__lc_result"
}

__lazyclash_prompt() {
    local __lc_status=$1
    __lazyclash_sync
    return "$__lc_status"
}
__lazyclash_cleanup() {
    if [ -n "${__lazyclash_dir:-}" ]; then
        command rm -f -- "$__lazyclash_dir/request" "$__lazyclash_dir/ack" "$__lazyclash_dir/owner.json" "$__lazyclash_dir/endpoint"
        command rmdir -- "$__lazyclash_dir" 2>/dev/null || :
    fi
}

__lazyclash_load() {
    # A readonly prompt configuration cannot host an additive hook.
    local __lc_decl __lc_flags __lc_attachment
    __lc_decl=$(__lazyclash_declaration PROMPT_COMMAND) || return 1
    __lc_flags=${__lc_decl#declare }; __lc_flags=${__lc_flags%% *}
    case $__lc_flags in *r*) return 1 ;; esac

    # These variables are deliberately not exported: child shells take their own snapshot.
    if [ "${__lazyclash_pid:-}" != "${BASHPID:-$$}" ] || [ -z "${__lazyclash_dir:-}" ]; then
        __lazyclash_pid=${BASHPID:-$$}
        __lc_attachment=$(@LAZYCLASH_EXECUTABLE@ __shell _attach --shell bash --pid "$__lazyclash_pid") || return 1
        __lazyclash_session=${__lc_attachment%%$'\n'*}
        __lc_attachment=${__lc_attachment#*$'\n'}
        __lazyclash_dir=${__lc_attachment%%$'\n'*}
        __lazyclash_endpoint=${__lc_attachment#*$'\n'}
        [ -n "$__lazyclash_session" ] && [ -d "$__lazyclash_dir" ] && [ -n "$__lazyclash_endpoint" ] || return 1
        unset LAZYCLASH_SHELL_BYPASS_BASE
        __lazyclash_processed=''; __lazyclash_applied=0; __lazyclash_port=0; __lazyclash_revision=''
        __lazyclash_names=(no_proxy NO_PROXY http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY)
    fi
    export LAZYCLASH_SHELL_SESSION="$__lazyclash_pid:$__lazyclash_session"
    # An already exported PROMPT_COMMAND also runs in child shells without
    # the hook. A case statement preserves the previous command's status.
    local __lc_prompt='case ${__lazyclash_dir:-} in ?*) __lazyclash_prompt "$?" && : ;; esac'
    # Before Bash 5.1 only element zero runs, even for an indexed array.
    if [[ $__lc_flags == -a* ]] && (( BASH_VERSINFO[0] > 5 || BASH_VERSINFO[0] == 5 && BASH_VERSINFO[1] >= 1 )); then
        if [[ ${PROMPT_COMMAND[*]-} != *'__lazyclash_prompt '* ]]; then PROMPT_COMMAND+=( "$__lc_prompt" ); fi
    elif [[ ${PROMPT_COMMAND:-} != *'__lazyclash_prompt '* ]]; then
        PROMPT_COMMAND="${PROMPT_COMMAND:+$PROMPT_COMMAND
}$__lc_prompt"
    fi
    # Bash has no additive EXIT hook; never replace an existing user trap.
    if [ -z "$(trap -p EXIT)" ]; then trap '__lazyclash_cleanup' EXIT; fi
    __lazyclash_sync

    if [ -n "${__lazyclash_revision:-}" ]; then @LAZYCLASH_EXECUTABLE@ __shell _finalize --session "$__lazyclash_session" || :; fi
}
if __lazyclash_load; then __lazyclash_status=0; else __lazyclash_status=$?; fi
unset -f __lazyclash_load
if [[ $__lazyclash_reexport == 1 ]]; then set -a; fi
unset __lazyclash_reexport
return "$__lazyclash_status"
