// A server that runs out of file descriptors. Run with a low limit
// (`ulimit -n 40`): the program dials its own HTTP server until no
// descriptor is left, with one more connection waiting that accept
// cannot take, then frees them and asks for a page. A server that gave
// up at the failed accept answers nothing.
//
// The argument says what happens while it is exhausted: "serve" frees
// the descriptors and expects an answer, "stop" cancels the server's
// context instead and expects it to return.

import "context"
import "http"
import "net"
import "os"
import "time"

fn hello(req: http.Request) -> http.Response {
    return http.response(200, "hello\n")
}

fn run(l: own net.Listener, ctx: own context.Context, done: own chan string) {
    match http.serve_ctx(l, http.fn_handler(hello), ctx) {
        Ok(_)  => done <- "server stopped"
        Err(e) => done <- f"server failed: {e.message()}"
    }
}

fn main() -> Result[(), Error] {
    let args = os.args()
    let mode = args.get(1) or "serve"
    let l = net.listen("127.0.0.1:0")?
    let addr = l.addr()
    let ctx = context.with_cancel(context.background())
    let done = chan string(1)
    spawn run(l, ctx.copy(), done.copy())

    // One descriptor kept back, so that the last connection is made
    // when the server has none left to accept it with.
    mut spare = Some(os.open("/dev/null")?)
    mut held = List[net.Conn]()
    mut refused = 0
    loop {
        match net.dial(addr) {
            Ok(c)  => held.push(c)
            Err(e) => {
                if !e.is_temporary() { panic(f"dial: {e.message()}") }
                refused += 1
                if let Some(f) = own spare {
                    f.close()
                    spare = None
                    continue
                }
                break
            }
        }
        if held.len() > 10000 { panic("the descriptor limit was not lowered") }
    }
    print(f"exhausted: {held.len() > 4} {refused}")
    // Long enough for accept to fail and for a first pause to pass, on
    // a machine that is busy too: at 100 ms the server's task had once
    // not run before the descriptors were given back, and no accept
    // failed.
    time.sleep(500 * time.millisecond)
    if mode == "stop" {
        ctx.cancel()
        let before = time.now()
        let said = <-done or "nothing"
        print(f"{said}, within two seconds: {time.since(before) < 2 * time.second}")
        return Ok(())
    }
    select {
        case said := <-done: print(said or "nothing")
        default:             print("server still up")
    }
    while let Some(c) = held.pop() { c.close() }
    time.sleep(100 * time.millisecond)
    for _ in 0..3 {
        match http.get(f"http://{addr}/") {
            Ok(resp) => print(f"{resp.status} {resp.body}")
            Err(e)   => print(f"get: {e.message()}")
        }
    }
    ctx.cancel()
    print(<-done or "nothing")
    return Ok(())
}
