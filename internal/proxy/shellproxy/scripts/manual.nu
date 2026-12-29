do --env {
@PROXY_SETUP@
    let socks = ($http_url | str replace 'http://' 'socks5h://')
    let previous = ($env.__LAZYCLASH_MANUAL? | default {})
    let names = ($env | columns)
    mut saved = if ($previous.pid? == $nu.pid) { $previous.vars } else { {} }
    mut changes = {http_proxy: $http_url, https_proxy: $http_url, all_proxy: $socks, HTTP_PROXY: $http_url, HTTPS_PROXY: $http_url, ALL_PROXY: $socks}
    for name in [no_proxy NO_PROXY] {
        if $name not-in ($saved | columns) {
            let present = ($name in $names)
            let old = if $present { $env | get $name } else { '' }
            $saved = ($saved | upsert $name {present: $present, old: $old})
        }
    }
    let base = ([$saved.no_proxy.old $saved.NO_PROXY.old] | str join ',')
    let entries = ([$base '@BYPASS@'] | str join ',' | split row -r '[,\r\n]' | each {|x| $x | str trim} | where {|x| $x != ''} | uniq)
    let bypass = if '*' in $entries { '*' } else { $entries | str join ',' }
    for name in [no_proxy NO_PROXY] {
        let entry = ($saved | get $name)
        if ($entry.last? != null) and (($name not-in $names) or (($env | get -o $name) != $entry.last)) { continue }
        $saved = ($saved | upsert $name ($entry | upsert last $bypass))
        $changes = ($changes | upsert $name $bypass)
    }
    load-env $changes
    $env.LAZYCLASH_SHELL_BYPASS_BASE = $"manual:($nu.pid)|($base)"
    $env.__LAZYCLASH_MANUAL = {pid: $nu.pid, vars: $saved}
}
# CLOSE
do --env {
    hide-env --ignore-errors http_proxy https_proxy all_proxy HTTP_PROXY HTTPS_PROXY ALL_PROXY
    let snapshot = ($env.__LAZYCLASH_MANUAL? | default {})
    if ($snapshot.pid? == $nu.pid) {
        for name in [no_proxy NO_PROXY] {
            let entry = ($snapshot.vars | get $name)
            if ($name in ($env | columns)) and (($env | get -o $name) == $entry.last) {
                if $entry.present { load-env { $name: $entry.old } } else { hide-env $name }
            }
        }
        hide-env --ignore-errors LAZYCLASH_SHELL_BYPASS_BASE __LAZYCLASH_MANUAL
    }
}
