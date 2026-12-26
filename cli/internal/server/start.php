<?php
// The web server shows this page when the app does not answer, such as after a restart of
// the server. It starts the app, which does nothing if it already runs, and the browser
// tries again. It takes no input, and says nothing about the server.
ini_set('display_errors', '0');
header_remove('X-Powered-By');
header('Content-Type: text/html; charset=utf-8');
header('Cache-Control: no-store');
http_response_code(503);
if (file_exists(@STOPPED@)) { // by a person, with null stop: this page starts nothing then
    header('Retry-After: 300');
    ?>
<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<title>Closed for now</title>
<p>Closed for now. Please come back later.</p>
</html>
<?php
    exit;
}
// At most every two seconds, because many visitors may come at once.
$file = @fopen(@LOCK@, 'c');
$due = !$file;
if ($file && flock($file, LOCK_EX | LOCK_NB)) {
    $last = fstat($file);
    $due = $last['size'] === 0 || abs(time() - $last['mtime']) >= 2;
    if ($due) {
        ftruncate($file, 0);
        fwrite($file, 'x');
        fflush($file);
    }
}
if ($due && function_exists('exec')) { // some hosts switch it off; then only cron starts the app
    exec('bash ' . @RUN@ . ' > /dev/null 2>&1 < /dev/null &');
}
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
