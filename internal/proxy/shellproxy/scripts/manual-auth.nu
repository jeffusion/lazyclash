do --env {
    let http_url = (try { input --suppress-output 'Authenticated HTTP URL for 127.0.0.1:@PORT@ (hidden): ' } catch { return })
    if ($http_url | is-empty) { return }
    if $http_url !~ @AUTH_PATTERN@ {
        print --stderr 'Invalid authenticated loopback URL; proxy variables preserved.'
        return
    }
    let socks = ($http_url | str replace 'http://' 'socks5h://')
    load-env {
        http_proxy: $http_url, https_proxy: $http_url, all_proxy: $socks
        HTTP_PROXY: $http_url, HTTPS_PROXY: $http_url, ALL_PROXY: $socks
    }
}
