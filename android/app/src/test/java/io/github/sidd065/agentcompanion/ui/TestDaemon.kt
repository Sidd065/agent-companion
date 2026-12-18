package io.github.sidd065.agentcompanion.ui

import io.github.sidd065.agentcompanion.App
import io.github.sidd065.agentcompanion.core.HostConfig
import io.github.sidd065.agentcompanion.core.Term
import io.github.sidd065.agentcompanion.net.ConnState
import io.github.sidd065.agentcompanion.net.HostConnection
import io.github.sidd065.agentcompanion.net.Noise
import io.github.sidd065.agentcompanion.net.SecureSocket
import io.github.sidd065.agentcompanion.net.decode
import io.github.sidd065.agentcompanion.net.params
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import java.io.File
import java.net.ServerSocket
import java.net.URI
import java.net.URLDecoder
import java.util.Base64
import java.util.UUID
import java.util.concurrent.CompletableFuture
import java.util.concurrent.TimeUnit

/**
 * A real agentc daemon for tests: its own home, settings and sockets, no tunnel, the test agent ("Fake ACP")
 * installed, and this "phone" paired with it. Terminals it starts are real tmux terminals.
 *
 * @param daemonBinary an agentc binary to run instead of the one built from this checkout, to check the app
 *   against an older daemon.
 */
internal class TestDaemon private constructor(
    private val tmp: File,
    private var process: Process,
    private val agentc: File,
    private val port: Int,
    private val env: Map<String, String>,
    val http: OkHttpClient,
    val config: HostConfig,
    private val deviceKey: Noise.KeyPair,
    /** A folder on the "computer" to work in. */
    val work: File,
    /** What `agentc version` printed. */
    val version: String,
) {
    companion object {
        /**
         * @param extraEnv more of the daemon's surroundings, on top of the usual ones (for instance a test
         *   screen that starts locked).
         * @param seed writes what the daemon is to find when it starts, given its state folder (where `sessions/`
         *   is) and the project folder.
         */
        fun start(
            daemonBinary: File? = null,
            extraEnv: Map<String, String> = emptyMap(),
            seed: (state: File, work: File) -> Unit = { _, _ -> },
            /** A stand-in Claude Code for this daemon; none by default. */
            claude: File? = null,
        ): TestDaemon {
            val userHome = System.getProperty("user.home")!!
            // Not under /tmp: unix socket paths are limited to 108 bytes.
            val tmp = File(userHome, ".cache/agc-td-" + UUID.randomUUID().toString().take(6)).apply { mkdirs() }
            val repoRoot = generateSequence(File(System.getProperty("user.dir")!!).canonicalFile) { it.parentFile }
                .firstOrNull { File(it, "daemon/go.mod").isFile } ?: error("Could not locate daemon/go.mod")
            val go = listOf(File(userHome, "tools/go-dl/go/bin/go"), File(userHome, ".local/go/bin/go"), File("/usr/local/go/bin/go"), File("/usr/bin/go"))
                .firstOrNull { it.canExecute() } ?: error("Go not found")
            fun build(out: File, pkg: String) {
                val p = ProcessBuilder(go.absolutePath, "build", "-o", out.absolutePath, pkg).directory(File(repoRoot, "daemon")).redirectErrorStream(true).start()
                val log = p.inputStream.bufferedReader().readText()
                check(p.waitFor() == 0) { "go build $pkg failed: $log" }
            }
            val agentc = daemonBinary ?: File(tmp, "agentc").also { build(it, ".") }
            val fakeacp = File(tmp, "fakeacp").also { build(it, "./cmd/fakeacp") }

            val home = File(tmp, "home").apply { mkdirs() }
            val work = File(home, "project").apply { mkdirs() }
            val cfg = File(tmp, "cfg/agentc").apply { mkdirs() }
            val rt = File(tmp, "rt").apply { mkdirs() }
            val port = ServerSocket(0).use { it.localPort }
            val url = "http://127.0.0.1:$port"
            // Only the test agent exists for this daemon, whatever is installed on the machine running the
            // tests: with a real agy, Claude Code or Codex on the PATH the app would offer and prefer those.
            File(cfg, "config.json").writeText(
                "{\"tunnel\":\"none\",\"listen\":\"127.0.0.1:$port\",\"publicUrl\":\"$url\"," +
                    "\"agyPath\":\"/nonexistent/agy\",\"claudePath\":\"${claude?.absolutePath ?: "/nonexistent/claude"}\",\"codexPath\":\"/nonexistent/codex\"}",
            )
            val env = mapOf(
                "HOME" to home.absolutePath,
                "SHELL" to "/bin/sh",
                "XDG_CONFIG_HOME" to File(tmp, "cfg").absolutePath,
                "XDG_STATE_HOME" to File(tmp, "st").apply { mkdirs() }.absolutePath,
                "XDG_DATA_HOME" to File(tmp, "dt").apply { mkdirs() }.absolutePath,
                "XDG_RUNTIME_DIR" to rt.absolutePath,
                "AGENTC_FAKE_ACP" to fakeacp.absolutePath,
                "FAKEACP_STATE_DIR" to File(tmp, "fake").apply { mkdirs() }.absolutePath,
                // The page a share link opens: a stand-in, so that this daemon offers share links whether or
                // not the real page was built into it. (The page itself is tested with the laptop app's tests.)
                "AGENTC_SHARE_PAGE_DIR" to File(tmp, "share-page").apply { mkdirs(); File(this, "index.html").writeText("<!doctype html><title>stand-in</title>") }.absolutePath,
                // The daemon's graphical desktop is a test screen that writes down what it is told. A test
                // never captures the screen of the machine it runs on.
                "AGENTC_DESKTOP" to "on",
                "AGENTC_DESKTOP_FAKE" to "1280x720",
                "AGENTC_DESKTOP_FAKE_LOG" to File(tmp, "desktop-events.jsonl").absolutePath,
                // A screen is let go of (and locked again) sooner than the eight seconds of a real daemon.
                "AGENTC_DESKTOP_LINGER" to "1200ms",
            ) + extraEnv
            fun run(vararg args: String): Pair<Int, String> {
                val p = ProcessBuilder(agentc.absolutePath, *args).apply { environment().putAll(env) }.redirectErrorStream(true).start()
                val out = p.inputStream.bufferedReader().readText()
                return p.waitFor() to out
            }
            val version = run("version").second.trim()
            seed(File(tmp, "st/agentc").apply { mkdirs() }, work)
            val process = ProcessBuilder(agentc.absolutePath, "serve", "--listen", "127.0.0.1:$port")
                .apply { environment().putAll(env) }
                .redirectErrorStream(true).redirectOutput(File(tmp, "daemon.log")).start()
            val sock = File(rt, "agentc/agentc.sock")
            val deadline = System.currentTimeMillis() + 10_000
            while (!sock.exists() && System.currentTimeMillis() < deadline) Thread.sleep(50)
            check(sock.exists()) { "daemon did not start: " + File(tmp, "daemon.log").readText() }

            val http = OkHttpClient.Builder().connectTimeout(10, TimeUnit.SECONDS).readTimeout(30, TimeUnit.SECONDS).build()
            val (code, pairOut) = run("pair", "--url", url)
            check(code == 0) { pairOut }
            val link = URI(Regex("http://127\\.0\\.0\\.1:\\d+/p/\\S+").find(pairOut)!!.value)
            val frag = link.rawFragment.split("&").associate { val kv = it.split("=", limit = 2); kv[0] to URLDecoder.decode(kv.getOrElse(1) { "" }, "UTF-8") }
            val deviceKey = Noise.generateKeyPair()
            val paired = CompletableFuture<JsonObject>()
            val pairing = SecureSocket(
                http = http, baseUrl = "${link.scheme}://${link.authority}",
                daemonKey = Base64.getUrlDecoder().decode(frag["k"]!!), deviceKey = deviceKey,
                hello = buildJsonObject { put("v", 1); put("purpose", "rpc"); put("name", "TestPhone"); put("platform", "android"); put("app", "test") },
                listener = object : SecureSocket.Listener {
                    override fun onOpen(socket: SecureSocket, reply: JsonObject) { paired.complete(reply) }
                    override fun onClosed(error: String?) { if (!paired.isDone) paired.completeExceptionally(RuntimeException(error ?: "closed")) }
                },
                mode = SecureSocket.MODE_PAIR, pairId = link.path.substringAfter("/p/"), psk = Base64.getUrlDecoder().decode(frag["s"]!!),
            )
            pairing.connect()
            val reply = paired.get(10, TimeUnit.SECONDS)
            pairing.close()
            val config = HostConfig(
                id = reply["hostId"]!!.jsonPrimitive.content, name = "dev-box", url = "${link.scheme}://${link.authority}", hostKey = frag["k"]!!,
                devicePub = Base64.getEncoder().encodeToString(deviceKey.publicKey), devicePrivWrapped = "test-wrapped",
                deviceId = reply["deviceId"]?.jsonPrimitive?.content.orEmpty(),
            )
            return TestDaemon(tmp, process, agentc, port, env, http, config, deviceKey, work, version)
        }
    }

    /**
     * The computer becomes unreachable: the daemon stops. Its state, its terminals and this phone's pairing
     * stay, as they do when the real service restarts or the network drops.
     */
    /**
     * The computer stops answering without anything being closed: what a connection is like when the network
     * under it went away, or the phone held the app while it was not in front. [unpause] ends it.
     */
    fun pause() {
        ProcessBuilder("kill", "-STOP", process.pid().toString()).start().waitFor(5, TimeUnit.SECONDS)
    }

    fun unpause() {
        ProcessBuilder("kill", "-CONT", process.pid().toString()).start().waitFor(5, TimeUnit.SECONDS)
    }

    fun goAway() {
        process.destroy()
        if (!process.waitFor(5, TimeUnit.SECONDS)) process.destroyForcibly().waitFor(3, TimeUnit.SECONDS)
    }

    /** What the daemon's test screen was told so far (see daemon/internal/desktop/fake.go), one thing per entry. */
    fun desktopEvents(): List<kotlinx.serialization.json.JsonObject> {
        val f = File(tmp, "desktop-events.jsonl")
        if (!f.exists()) return emptyList()
        return f.readLines().filter { it.isNotBlank() }.mapNotNull { line ->
            runCatching { io.github.sidd065.agentcompanion.core.AppJson.parseToJsonElement(line).jsonObject }.getOrNull()
        }
    }

    /** The end of the daemon's own log, for a failing test to show. */
    fun logTail(chars: Int = 3000): String = runCatching { File(tmp, "daemon.log").readText().takeLast(chars) }.getOrDefault("(no log)")

    /** The computer is reachable again, at the same address. */
    fun comeBack() {
        val sock = File(tmp, "rt/agentc/agentc.sock")
        sock.delete()
        process = ProcessBuilder(agentc.absolutePath, "serve", "--listen", "127.0.0.1:$port")
            .apply { environment().putAll(env) }
            .redirectErrorStream(true).redirectOutput(ProcessBuilder.Redirect.appendTo(File(tmp, "daemon.log"))).start()
        val deadline = System.currentTimeMillis() + 10_000
        while (!sock.exists() && System.currentTimeMillis() < deadline) Thread.sleep(50)
        check(sock.exists()) { "daemon did not come back: " + File(tmp, "daemon.log").readText().takeLast(2000) }
    }

    fun stop() {
        runCatching {
            ProcessBuilder("tmux", "-S", File(tmp, "rt/agentc/tmux.sock").absolutePath, "kill-server").apply { environment().putAll(env) }.start().waitFor(5, TimeUnit.SECONDS)
        }
        runCatching { process.destroy(); if (!process.waitFor(3, TimeUnit.SECONDS)) process.destroyForcibly() }
        runCatching { http.dispatcher.executorService.shutdown() }
        tmp.deleteRecursively()
    }

    /**
     * Makes every thread on this computer look as if it was last used [days] days ago. The daemon is stopped
     * for it and started again: what it knows about a thread is in a file of its own.
     */
    fun ageThreads(days: Int) {
        goAway()
        val shift = days * 86_400_000L
        val files = File(tmp, "st/agentc/sessions").listFiles { f -> f.name.endsWith(".json") }.orEmpty()
        check(files.isNotEmpty()) { "no threads to age in $tmp" }
        for (f in files) {
            // {"meta": {..., "createdAt": ms, "updatedAt": ms}, "seq": n, "items": [...]}
            val saved = io.github.sidd065.agentcompanion.core.AppJson.parseToJsonElement(f.readText()).jsonObject
            val meta = saved["meta"]!!.jsonObject
            check("updatedAt" in meta) { "no updatedAt in ${f.name}: ${meta.keys}" }
            val aged = buildJsonObject {
                meta.forEach { (k, v) -> if (k == "updatedAt" || k == "createdAt") put(k, v.jsonPrimitive.content.toLong() - shift) else put(k, v) }
            }
            f.writeText(buildJsonObject { saved.forEach { (k, v) -> put(k, if (k == "meta") aged else v) } }.toString())
        }
        comeBack()
    }

    /**
     * A connection to this computer that has not been started: nothing is known from it yet, as for a computer
     * the app has not reached so far. [name] is what the app calls the computer.
     */
    fun newConnection(name: String = config.name): HostConnection = HostConnection(
        config = config.copy(name = name), http = http, deviceName = "TestPhone",
        onNotifySeq = { _, _ -> }, lastNotifSeq = { 0L }, keyPairProvider = { deviceKey },
    )

    /**
     * A live connection that the app's screens will use as the selected computer. [lastSeenNotification] is the
     * highest notification number the phone remembers from this computer (0: it never had one); the connection
     * keeps it up to date, as the app does in its settings.
     */
    fun connect(app: App, lastSeenNotification: java.util.concurrent.atomic.AtomicLong = java.util.concurrent.atomic.AtomicLong(0)): HostConnection = runBlocking {
        val c = HostConnection(
            config = config, http = http, deviceName = "TestPhone",
            onNotifySeq = { _, seq -> lastSeenNotification.accumulateAndGet(seq) { a, b -> maxOf(a, b) } },
            lastNotifSeq = { lastSeenNotification.get() }, keyPairProvider = { deviceKey },
        )
        c.start()
        withTimeout(10_000) { c.rpc.state.first { it is ConnState.Connected } }
        c.refreshSessions(force = true)
        c.refreshTerms()
        // The app builds its own connection for every saved host, a moment after the settings change, and that
        // one cannot work here (it needs the phone's key store). Put this connection in its place, in the app's
        // table as well as in the list screens read, so that the app keeps it when it catches up.
        val graph = app.graph
        graph.prefs.update { it.copy(hosts = listOf(config), activeHostId = config.id) }
        val table = graph.javaClass.getDeclaredField("conns").apply { isAccessible = true }
        val list = graph.javaClass.getDeclaredField("_connections").apply { isAccessible = true }
        synchronized(graph) {
            @Suppress("UNCHECKED_CAST")
            (table.get(graph) as HashMap<String, HostConnection>).put(config.id, c)?.takeIf { it !== c }?.close()
            @Suppress("UNCHECKED_CAST")
            (list.get(graph) as kotlinx.coroutines.flow.MutableStateFlow<List<HostConnection>>).value = listOf(c)
        }
        CurrentHost.id = config.id
        ExplicitHostChoice.hostId = config.id
        c
    }

    /** The same for several computers at once, in the order the app lists them; the first is the selected one. */
    fun installAll(app: App, conns: List<HostConnection>) = runBlocking {
        val graph = app.graph
        graph.prefs.update { it.copy(hosts = conns.map { c -> c.config }, activeHostId = conns.first().config.id) }
        val table = graph.javaClass.getDeclaredField("conns").apply { isAccessible = true }
        val list = graph.javaClass.getDeclaredField("_connections").apply { isAccessible = true }
        synchronized(graph) {
            @Suppress("UNCHECKED_CAST")
            val t = table.get(graph) as HashMap<String, HostConnection>
            for (c in conns) t.put(c.config.id, c)?.takeIf { it !== c }?.close()
            @Suppress("UNCHECKED_CAST")
            (list.get(graph) as kotlinx.coroutines.flow.MutableStateFlow<List<HostConnection>>).value = conns
        }
        CurrentHost.id = conns.first().config.id
        ExplicitHostChoice.hostId = conns.first().config.id
    }

    /**
     * A terminal the size of a phone held upright, running [program] (a shell script that prints "READY" when
     * it has drawn everything and then keeps running).
     */
    fun startTerminal(conn: HostConnection, program: String, cols: Int = 46, rows: Int = 24): Term = runBlocking {
        val script = File(work, "show-${System.nanoTime()}.sh").apply { writeText(program); setExecutable(true) }
        val t = conn.rpc.call("term.create", params {
            put("kind", "cmd"); put("cwd", work.absolutePath); put("command", script.absolutePath); put("cols", cols); put("rows", rows)
        }).decode(Term.serializer())
        withTimeout(15_000) { while (!conn.captureTerm(t.id, 0).text.contains("READY")) delay(100) }
        conn.refreshTerms()
        t
    }

    /** A plain shell terminal with a name of its own, returned as soon as the daemon has made it. */
    fun startShell(conn: HostConnection, name: String): Term = runBlocking {
        conn.rpc.call("term.create", params {
            put("kind", "shell"); put("cwd", work.absolutePath); put("name", name); put("cols", 46); put("rows", 24)
        }).decode(Term.serializer())
    }

    /** A thread with the test agent that has finished its first turn. */
    fun startThread(conn: HostConnection, title: String, prompt: String): String = runBlocking {
        val id = createThread(conn, title, prompt)
        awaitIdle(conn, id)
        id
    }

    /** A thread with the test agent, returned while its first turn is under way (give it a `[slow:N]` prompt). */
    fun startThreadAtWork(conn: HostConnection, title: String, prompt: String): String = runBlocking {
        val id = createThread(conn, title, prompt)
        withTimeout(30_000) {
            while (true) {
                conn.refreshSessions(force = true)
                if (conn.session(id)?.state == "running") break
                delay(100)
            }
        }
        id
    }

    private suspend fun createThread(conn: HostConnection, title: String, prompt: String): String {
        val res = conn.rpc.call("session.create", params {
            put("agent", "fakeacp"); put("cwd", work.absolutePath); put("title", title)
            put("prompt", buildJsonObject { put("text", prompt); put("attachments", buildJsonArray { }) })
        }, timeoutMs = 60_000).jsonObject
        return res["session"]!!.jsonObject["id"]!!.jsonPrimitive.content
    }

    /**
     * Someone who opened a share link: a connection the way the browser page makes it, over the app's own
     * transport. [url] is the link. What the daemon sends is kept in [Guest.seen].
     */
    class Guest(val socket: SecureSocket) {
        val seen = java.util.concurrent.CopyOnWriteArrayList<String>()
        private var nextId = 0

        /** Asks for something and returns the answer's text (its "result" or its "error"). */
        fun call(method: String, vararg pairs: Pair<String, String>): String {
            val id = ++nextId
            val params = pairs.joinToString(",") { (k, v) -> "\"$k\":" + kotlinx.serialization.json.JsonPrimitive(v).toString() }
            check(socket.sendText("{\"id\":$id,\"method\":\"$method\",\"params\":{$params}}")) { "the guest's connection is closed" }
            val deadline = System.currentTimeMillis() + 20_000
            while (System.currentTimeMillis() < deadline) {
                seen.firstOrNull { it.startsWith("{\"id\":$id,") }?.let { return it }
                Thread.sleep(20)
            }
            error("no answer to $method; got: $seen")
        }

        fun close() = socket.close()
    }

    fun guest(url: String): Guest {
        val id = url.substringAfter("/s/").substringBefore("#")
        val key = Base64.getUrlDecoder().decode(url.substringAfter("#"))
        val opened = java.util.concurrent.CountDownLatch(1)
        var failed: String? = null
        lateinit var guest: Guest
        val socket = SecureSocket(
            http, config.url, Base64.getUrlDecoder().decode(config.hostKey),
            Noise.generateKeyPair(), buildJsonObject { put("v", 1); put("purpose", "share") },
            object : SecureSocket.Listener {
                override fun onOpen(socket: SecureSocket, reply: kotlinx.serialization.json.JsonObject) = opened.countDown()
                override fun onText(text: String) { guest.seen += text }
                override fun onClosed(error: String?) { failed = error ?: "closed"; opened.countDown() }
            },
            mode = SecureSocket.MODE_SHARE, pairId = id, psk = key,
        )
        guest = Guest(socket)
        socket.connect()
        check(opened.await(15, TimeUnit.SECONDS) && socket.isOpen) { "the link did not open: $failed" }
        return guest
    }

    /** Waits until the thread has finished at least one turn and is waiting for the user. */
    fun awaitIdle(conn: HostConnection, sessionId: String) = runBlocking {
        withTimeout(30_000) {
            while (true) {
                conn.refreshSessions(force = true)
                val s = conn.session(sessionId)
                if (s != null && s.state == "idle" && s.turns >= 1) break
                delay(150)
            }
        }
    }
}
