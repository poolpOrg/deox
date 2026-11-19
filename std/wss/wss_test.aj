// Offline: a throwaway authority made with the `openssl` command, as
// the tests of tls and https make theirs, and a server on the
// loopback. Without the command the test says so and passes.
import "context"
import "http"
import "https"
import "net"
import "os"
import "process"
import "strings"
import "sync"
import "tls"
import "websocket"

fn openssl(dir: string, line: string) {
    var cmd = process.command("openssl", strings.split(line, " "))
    cmd.dir = dir.copy()
    match cmd.run() {
        Ok(out) => assert(out.status == 0, f"openssl {line}: {out.stderr}")
        Err(e)  => panic(f"openssl {line}: {e.message()}")
    }
}

// A directory with ca.pem, an authority made for the test, and
// server.pem and server.key for localhost; None, with a line saying
// so, when there is no openssl command to make them.
fn pki() -> Option[string] {
    match process.run("openssl", strings.split("version", " ")) {
        Ok(out) => {
            if out.status != 0 {
                print("skipped: the openssl command does not run")
                return None
            }
        }
        Err(_)  => {
            print("skipped: no openssl command to make certificates with")
            return None
        }
    }
    let dir = f"{os.temp_dir()}/aljuna-wss-test-{os.pid()}"
    discard os.remove_all(dir)
    os.mkdir_all(dir) or panic("creating " + dir)
    let cnf = "[req]\ndistinguished_name = dn\nprompt = no\n[dn]\nCN = unused\n[ca_ext]\nbasicConstraints = critical,CA:TRUE\nkeyUsage = critical,keyCertSign,cRLSign\n[server_ext]\nbasicConstraints = CA:FALSE\nsubjectAltName = DNS:localhost,IP:127.0.0.1\n"
    os.write_file(dir + "/cnf", cnf) or panic("writing the openssl configuration")
    let key = "-newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -config cnf"
    openssl(dir, f"req -x509 {key} -keyout ca.key -out ca.pem -days 2 -subj /O=AljunaTest/CN=TestCA -extensions ca_ext")
    openssl(dir, f"req -new {key} -keyout server.key -out server.csr -subj /O=AljunaTest/CN=localhost")
    openssl(dir, "x509 -req -days 2 -extfile cnf -CAcreateserial -in server.csr -CA ca.pem -CAkey ca.key -out server.pem -extensions server_ext")
    return Some(dir)
}

fn echo(conn: own websocket.Conn) {
    var c = conn
    loop {
        let m = c.read() or break
        c.write(m) or break
    }
}

fn packed() -> websocket.Options {
    var o = websocket.options()
    o.compression = true
    return o
}

fn handle(req: http.Request) -> http.Response {
    return websocket.upgrade(req, packed(), echo)
}

fn serve_tls(l: own tls.Listener, ctx: own context.Context) {
    discard https.server().serve_ctx(l, http.fn_handler(handle), ctx)
}

fn serve_plain(l: own net.Listener, ctx: own context.Context) {
    discard http.serve_ctx(l, http.fn_handler(handle), ctx)
}

fn text_of(m: websocket.Message) -> string {
    return match m {
        Text(s)   => "T:" + s
        Binary(b) => "B:" + b
    }
}

fn send_numbers(tx: own websocket.Sender, n: int, wg: own sync.WaitGroup) {
    for i in 0..n { discard tx.write_text(f"{i}:" + strings.repeat("p", 3000)) }
    wg.done()
}

@test fn wss_is_websocket_over_tls() -> Result[(), Error] {
    let dir = pki() or return Ok(())
    let l = match https.listen("127.0.0.1:0", tls.server_config(dir + "/server.pem", dir + "/server.key")) {
        Ok(l)  => l
        Err(e) => panic(e.message())
    }
    let addr = l.addr()
    let colon = strings.last_index(addr, ":") or 0
    let port = addr[colon..].copy()
    let ctx = context.with_cancel(context.background())
    spawn serve_tls(l, ctx.copy())

    var trusting = tls.config()
    trusting.roots_file = dir + "/ca.pem"
    var c = dial_with(f"wss://localhost{port}/", packed(), trusting)?
    assert(c.is_compressed(), "the extension over TLS")
    c.write_text("over tls")?
    assert(text_of(c.read()?) == "T:over tls", "a message over TLS")
    let big = strings.repeat("0123456789abcdef", 40000)
    c.write_binary(big)?
    assert(text_of(c.read()?) == "B:" + big, "640 KiB over TLS")
    // A writer in another task while this one reads: one TLS session
    // carries both directions.
    let wg = sync.wait_group()
    wg.add(1)
    spawn send_numbers(c.sender(), 30, wg.copy())
    for i in 0..30 {
        assert(strings.starts_with(text_of(c.read()?), f"T:{i}:"), "messages from the other task, in order")
    }
    wg.wait()
    c.close(websocket.normal, "")?

    // The certificate is verified as https verifies it.
    match dial(f"wss://localhost{port}/", websocket.options()) {
        Ok(_)  => panic("trusted an authority nobody trusts")
        Err(e) => assert(strings.starts_with(e.message(), "tls: certificate"), e.message())
    }
    match dial_with(f"wss://127.0.0.1{port}/", websocket.options(), trusting) {
        Ok(_)  => { }
        Err(e) => panic("the address is in the certificate: " + e.message())
    }
    var other = trusting.copy()
    other.server_name = "other.example"
    match dial_with(f"wss://localhost{port}/", websocket.options(), other) {
        Ok(_)  => panic("a name the certificate does not hold")
        Err(e) => assert(strings.starts_with(e.message(), "tls: certificate"), e.message())
    }
    // A context ends a dial; the handshake's own timeout is websocket's.
    let silent = net.listen("127.0.0.1:0") or panic("listen")
    let silent_addr = silent.addr()
    var quick = websocket.options()
    quick.handshake_timeout = 30000000
    match dial_with(f"wss://{silent_addr}/", quick, trusting) {
        Ok(_)  => panic("a handshake with a server that says nothing")
        Err(e) => assert(e.message() == "websocket: timeout", e.message())
    }
    let done = context.with_cancel(context.background())
    done.cancel()
    match dial_ctx(done, f"wss://{silent_addr}/", websocket.options(), trusting) {
        Ok(_)  => panic("dialed with a context that is done")
        Err(e) => assert(e.message() == "websocket: cancelled", e.message())
    }
    ctx.cancel()
    discard os.remove_all(dir)
    return Ok(())
}

@test fn one_dial_takes_both_schemes() -> Result[(), Error] {
    let l = net.listen("127.0.0.1:0") or panic("listen")
    let addr = l.addr()
    let ctx = context.with_cancel(context.background())
    spawn serve_plain(l, ctx.copy())
    var c = dial(f"ws://{addr}/", websocket.options())?
    c.write_text("plain")?
    assert(text_of(c.read()?) == "T:plain", "ws:// through wss.dial")
    c.close(websocket.normal, "")?
    // websocket's own dial names this package for the other scheme.
    match websocket.dial(f"wss://{addr}/", websocket.options()) {
        Ok(_)  => panic("websocket dialed wss://")
        Err(e) => assert(e.message() == "websocket: scheme wss: the wss package dials it", e.message())
    }
    match dial("https://example.com/", websocket.options()) {
        Ok(_)  => panic("dialed https://")
        Err(e) => assert(e.message() == "websocket: scheme https: a WebSocket URL starts with ws:// or wss://", e.message())
    }
    match dial("wss:///nowhere", websocket.options()) {
        Ok(_)  => panic("dialed nowhere")
        Err(e) => assert(e.message() == "websocket: a WebSocket URL without a host", e.message())
    }
    ctx.cancel()
    return Ok(())
}
