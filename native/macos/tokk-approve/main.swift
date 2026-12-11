import Foundation
import LocalAuthentication

let maxReasonCharacters = 200
let maxTimeoutSeconds = 3600.0
let stopGraceSeconds = 1.0

let usage = """
Usage: tokk-approve --reason "<text shown in the dialog>" --timeout <seconds>

Asks the macOS owner to authenticate (Touch ID or password) and prints one JSON line:
  {"v":1,"result":"approved"|"denied"|"timeout"|"unavailable","detail":"..."}
Exit codes: 0 approved, 3 denied or timeout, 10 unavailable, 2 invalid arguments,
143 cancelled by SIGTERM or SIGINT.

"""

func jsonString(_ s: String) -> String {
    let data = try! JSONSerialization.data(withJSONObject: s, options: [.fragmentsAllowed, .withoutEscapingSlashes])
    return String(data: data, encoding: .utf8)!
}

let finishLock = NSLock()
var finished = false

func finish(_ result: String, _ detail: String?, _ code: Int32) -> Never {
    finishLock.lock()
    if finished {
        finishLock.unlock()
        while true { sleep(60) }
    }
    finished = true
    var line = "{\"v\":1,\"result\":\(jsonString(result))"
    if let detail = detail { line += ",\"detail\":\(jsonString(detail))" }
    line += "}\n"
    FileHandle.standardOutput.write(line.data(using: .utf8)!)
    exit(code)
}

func invalid(_ detail: String) -> Never {
    finish("invalid_input", detail, 2)
}

func sanitize(_ s: String) -> String {
    var scalars = String.UnicodeScalarView()
    for u in s.unicodeScalars {
        if u == "\n" || u == "\r" || u == "\t" {
            scalars.append(" ")
            continue
        }
        switch u.properties.generalCategory {
        case .spaceSeparator:
            scalars.append(" ")
        case .control, .format, .lineSeparator, .paragraphSeparator, .surrogate, .privateUse, .unassigned:
            continue
        default:
            scalars.append(u)
        }
    }
    let collapsed = String(scalars).split(separator: " ", omittingEmptySubsequences: true).joined(separator: " ")
    return String(collapsed.prefix(maxReasonCharacters)).trimmingCharacters(in: .whitespaces)
}

func parseArgs() -> (reason: String, timeout: Double) {
    let args = Array(CommandLine.arguments.dropFirst())
    var reason: String?
    var timeout: Double?
    var i = 0
    while i < args.count {
        switch args[i] {
        case "--help", "-h":
            FileHandle.standardOutput.write(usage.data(using: .utf8)!)
            exit(0)
        case "--reason":
            guard i + 1 < args.count else { invalid("--reason needs a value") }
            guard reason == nil else { invalid("--reason given twice") }
            reason = args[i + 1]
            i += 2
        case "--timeout":
            guard i + 1 < args.count else { invalid("--timeout needs a value") }
            guard timeout == nil else { invalid("--timeout given twice") }
            guard let t = Double(args[i + 1]), t.isFinite, t > 0, t <= maxTimeoutSeconds else {
                invalid("--timeout must be a number of seconds in (0, \(Int(maxTimeoutSeconds))]")
            }
            timeout = t
            i += 2
        default:
            invalid("unexpected argument; see --help")
        }
    }
    guard let r = reason else { invalid("--reason is required") }
    guard let t = timeout else { invalid("--timeout is required") }
    let clean = sanitize(r)
    if clean.isEmpty { invalid("--reason is empty after removing control characters") }
    return (clean, t)
}

let (reason, timeout) = parseArgs()
let env = ProcessInfo.processInfo.environment

if env["TOKK_APPROVE_DRY_UNAVAILABLE"] == "1" {
    finish("unavailable", "dry run: forced unavailable; reason=\(reason)", 10)
}

// All state below is touched on the main queue only.
var context: LAContext?
var pending: (result: String, detail: String?, code: Int32)?

func requestStop(_ result: String, _ detail: String?, _ code: Int32) {
    if pending != nil { return }
    pending = (result, detail, code)
    guard let ctx = context else { finish(result, detail, code) }
    ctx.invalidate()
    // The completion handler normally finishes; this is the backstop.
    DispatchQueue.main.asyncAfter(deadline: .now() + stopGraceSeconds) { finish(result, detail, code) }
}

func installSignalHandler(_ sig: Int32) -> DispatchSourceSignal {
    signal(sig, SIG_IGN)
    let src = DispatchSource.makeSignalSource(signal: sig, queue: .main)
    src.setEventHandler { requestStop("cancelled", nil, 143) }
    src.resume()
    return src
}

let signalSources = [installSignalHandler(SIGTERM), installSignalHandler(SIGINT)]

DispatchQueue.main.asyncAfter(deadline: .now() + timeout) {
    requestStop("timeout", "approval timeout expired", 3)
}

func describe(_ error: NSError?) -> String {
    guard let e = error else { return "unknown error" }
    return "LAError \(e.code): \(sanitize(e.localizedDescription))"
}

func startEvaluation() {
    let ctx = LAContext()
    var probe: NSError?
    guard ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: &probe) else {
        finish("unavailable", "cannot evaluate policy: \(describe(probe))", 10)
    }
    context = ctx
    ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, error in
        DispatchQueue.main.async {
            if let p = pending { finish(p.result, p.detail, p.code) }
            if ok { finish("approved", "authenticated", 0) }
            let ns = error as NSError?
            // authenticationFailed, userCancel and userFallback are the owner saying no.
            if let ns = ns, ns.domain == LAError.errorDomain, [-1, -2, -3].contains(ns.code) {
                finish("denied", describe(ns), 3)
            }
            finish("unavailable", describe(ns), 10)
        }
    }
}

FileHandle.standardError.write("ready\n".data(using: .utf8)!)
if env["TOKK_APPROVE_DRY_HANG"] != "1" {
    DispatchQueue.main.async { startEvaluation() }
}
dispatchMain()
