<?php
// The web server shows this page when the app does not answer, such as after a restart of
// the server. It starts the app, which does nothing if it already runs, and the browser
// tries again. It takes no input, and says nothing about the server.
ini_set('display_errors', '0');
if (function_exists('exec')) { // some hosts switch it off; then only cron starts the app
    exec('bash ' . @RUN@ . ' > /dev/null 2>&1 < /dev/null &');
}
http_response_code(503);
header_remove('X-Powered-By');
header('Content-Type: text/html; charset=utf-8');
header('Cache-Control: no-store');
header('Retry-After: 3');
?>
<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<meta http-equiv="refresh" content="3">
<title>Starting</title>
<p>Starting, one moment.</p>
</html>
