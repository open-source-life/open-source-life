package com.opensourcelife.mobile

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.os.Build
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.InetAddress
import java.net.ServerSocket
import java.net.URI
import java.net.URL
import java.security.MessageDigest
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong

data class LocalNodeEndpoint(val origin: String, val token: String, val capability: String = "")

/**
 * Supervises the bundled universal Open Source Life Go node binary (`libosl.so`)
 * on loopback HTTP so Android is a full offline-first mesh node identical to
 * macOS, Linux, and Docker nodes.
 */
object LocalNodeManager {
    private val lock = Any()
    private val networkCallbackRegistered = AtomicBoolean(false)
    private val meshSyncExecutor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "osl-mesh-sync").apply { isDaemon = true }
    }
    private val lastMeshNudgeMs = AtomicLong(0L)

    @Volatile private var appContextRef: Context? = null
    @Volatile private var process: Process? = null
    @Volatile private var activeOrigin: String? = null
    @Volatile private var activeToken: String? = null
    @Volatile private var activeCapability: String? = null

    fun binaryFile(context: Context): File =
        File(context.applicationInfo.nativeLibraryDir, "libosl.so")

    fun dataDir(context: Context): File =
        File(context.filesDir, "node")

    fun isAvailable(context: Context): Boolean {
        val bin = binaryFile(context)
        return bin.isFile && bin.canExecute()
    }

    fun isRunning(): Boolean {
        val proc = process ?: return false
        return proc.isAlive && !activeOrigin.isNullOrBlank()
    }

    fun currentOrigin(): String? = if (isRunning()) activeOrigin else null

    /** Ensures the local embedded node is running and returns its loopback origin + owner sync token. */
    fun ensureRunning(context: Context): LocalNodeEndpoint {
        val appContext = context.applicationContext
        appContextRef = appContext
        val config = ServerConfig(appContext)
        synchronized(lock) {
            val runningProc = process
            val origin = activeOrigin
            val token = activeToken
            val capability = activeCapability
            if (runningProc != null && runningProc.isAlive && !origin.isNullOrBlank() && !token.isNullOrBlank() && !capability.isNullOrBlank() && probeReadyWithRetry(origin, capability)) {
                config.activateLocalNode(origin, token)
                return LocalNodeEndpoint(origin, token, capability)
            }
            stopLocked()

            val bin = binaryFile(appContext)
            if (!bin.isFile || !bin.canExecute()) {
                throw IOException("Local node binary unavailable")
            }
            val dir = dataDir(appContext).apply { mkdirs() }
            val privateDir = File(dir, "private").apply { mkdirs() }
            val serviceUrlFile = File(dir, "service-url")
            val listenAddr = chooseListenAddress(serviceUrlFile)
            serviceUrlFile.delete()

            val dnsFile = File(privateDir, "dns-servers")
            val initialDns = refreshDnsServers(appContext, dnsFile)
            registerDnsWatcher(appContext, dnsFile)

            val nodeName = (Build.MODEL ?: "Android").trim().ifEmpty { "Android" }

            val pb = ProcessBuilder(
                bin.absolutePath,
                "serve",
                "--mode", "local",
                "--listen", listenAddr,
                "--data-dir", dir.absolutePath,
                "--node-name", nodeName,
            )
            pb.directory(dir)
            pb.redirectErrorStream(true)
            val storageRoot = AndroidVaultStorage.primaryStorageRoot()
            pb.environment().apply {
                put("HOME", appContext.filesDir.absolutePath)
                put("TMPDIR", appContext.cacheDir.absolutePath)
                put("SSL_CERT_DIR", "/apex/com.android.conscrypt/cacerts:/system/etc/security/cacerts")
                put("OSL_DNS_FILE", dnsFile.absolutePath)
                if (storageRoot.isNotEmpty()) put("OSL_STORAGE_ROOT", storageRoot)
                if (initialDns.isNotEmpty()) put("OSL_DNS", initialDns)
            }

            val proc = pb.start()
            process = proc
            startLogDrainer(proc, File(dir, "node.log"))

            val startedOrigin = waitForReady(proc, serviceUrlFile, privateDir)
                ?: run {
                    stopLocked()
                    throw IOException("Local node did not become ready")
                }

            val widgetToken = runCatching { File(privateDir, "widget-token").readText().trim() }.getOrNull().orEmpty()
            val localCapability = runCatching { File(privateDir, "local-capability").readText().trim() }.getOrNull().orEmpty()
            if (widgetToken.isBlank() || localCapability.isBlank()) {
                stopLocked()
                throw IOException("Local node credentials unavailable")
            }

            activeOrigin = startedOrigin
            activeToken = widgetToken
            activeCapability = localCapability
            config.activateLocalNode(startedOrigin, widgetToken)
            return LocalNodeEndpoint(startedOrigin, widgetToken, localCapability)
        }
    }

    /** Joins this Android node to an existing mesh peer by calling its local mesh API. */
    fun addMeshPeer(context: Context, peerUrl: String, clusterKey: String, name: String = ""): JSONObject {
        val ep = ensureRunning(context)
        val body = JSONObject().put("url", peerUrl.trim())
        if (clusterKey.isNotBlank()) body.put("cluster_key", clusterKey.trim())
        if (name.isNotBlank()) body.put("name", name.trim())
        return ServerClient(ep.origin, ep.token).request("/api/v1/mesh/peers", body).json
    }

    /** Asynchronously wakes the local node's mesh sync (and optionally reconnects SSE streams). */
    fun nudgeMeshSync(reconnect: Boolean = false, minIntervalMs: Long = 2_000L) {
        val origin = activeOrigin ?: return
        val token = activeToken ?: return
        if (!isRunning()) return
        // Skip pointless remote peer sync nudges when the device has no active network.
        val ctx = appContextRef
        if (ctx != null && !hasActiveNetwork(ctx)) return
        val now = System.currentTimeMillis()
        val prev = lastMeshNudgeMs.get()
        if (now - prev < minIntervalMs) return
        if (!lastMeshNudgeMs.compareAndSet(prev, now)) return
        meshSyncExecutor.execute {
            val path = if (reconnect) "/api/v1/mesh/sync?reconnect=1" else "/api/v1/mesh/sync"
            runCatching { ServerClient(origin, token).request(path, JSONObject()) }
        }
    }

    fun stop() {
        synchronized(lock) { stopLocked() }
    }

    private fun stopLocked() {
        val old = process
        process = null
        activeOrigin = null
        activeToken = null
        activeCapability = null
        if (old != null) {
            runCatching {
                old.destroy()
                if (!old.waitFor(5, TimeUnit.SECONDS)) {
                    old.destroyForcibly()
                    old.waitFor(2, TimeUnit.SECONDS)
                }
            }
        }
    }

    /**
     * Reuse the last loopback port when available (matching macOS backgroundListenAddress)
     * so WebView storage, theme preferences, drafts, and recordings stay on one stable origin.
     */
    internal fun chooseListenAddress(serviceUrlFile: File): String {
        val saved = runCatching { serviceUrlFile.readText().trim() }.getOrNull().orEmpty()
        if (ServerOrigin.isLoopback(saved)) {
            val port = runCatching { URI(saved).port }.getOrDefault(-1)
            if (port in 1024..65535 && isLoopbackPortFree(port)) {
                return "127.0.0.1:$port"
            }
        }
        return "127.0.0.1:0"
    }

    private fun isLoopbackPortFree(port: Int): Boolean = runCatching {
        ServerSocket(port, 1, InetAddress.getByName("127.0.0.1")).use { true }
    }.getOrDefault(false)

    private fun waitForReady(proc: Process, serviceUrlFile: File, privateDir: File): String? {
        val capFile = File(privateDir, "local-capability")
        val deadline = System.currentTimeMillis() + 60_000L
        while (System.currentTimeMillis() < deadline) {
            if (!proc.isAlive) return null
            if (serviceUrlFile.isFile) {
                val candidate = runCatching { serviceUrlFile.readText().trim() }.getOrNull().orEmpty()
                val capability = runCatching { capFile.readText().trim() }.getOrNull().orEmpty()
                if (ServerOrigin.isLoopback(candidate) && capability.isNotBlank() && probeReady(candidate, capability)) {
                    return candidate
                }
            }
            try {
                Thread.sleep(60L)
            } catch (_: InterruptedException) {
                return null
            }
        }
        return null
    }

    private fun probeReadyWithRetry(origin: String, capability: String): Boolean {
        if (probeReady(origin, capability)) return true
        // Retry once so a brief GC or I/O stall never kills a healthy running node.
        return probeReady(origin, capability)
    }

    /**
     * Zero-SQLite readiness check identical to macOS desktopReady (`HEAD /auth/local`),
     * verifying X-OSL-Instance == sha256(capability) over Proxy.NO_PROXY loopback.
     */
    internal fun probeReady(origin: String, capability: String): Boolean = runCatching {
        val conn = ServerClient.defaultOpenConnection(URL("$origin/auth/local"))
        try {
            conn.instanceFollowRedirects = false
            conn.connectTimeout = 2_000
            conn.readTimeout = 3_000
            conn.requestMethod = "HEAD"
            conn.responseCode == 204 && conn.getHeaderField("X-OSL-Instance") == sha256Hex(capability)
        } finally {
            conn.disconnect()
        }
    }.getOrDefault(false)

    internal fun sha256Hex(value: String): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(value.toByteArray(Charsets.UTF_8))
        val out = StringBuilder(digest.size * 2)
        for (b in digest) {
            out.append(String.format("%02x", b.toInt() and 0xff))
        }
        return out.toString()
    }

    private fun hasActiveNetwork(context: Context): Boolean = runCatching {
        val cm = context.getSystemService(ConnectivityManager::class.java)
        cm?.activeNetwork != null
    }.getOrDefault(true)

    private fun startLogDrainer(proc: Process, logFile: File) {
        Thread({
            runCatching {
                proc.inputStream.bufferedReader().use { reader ->
                    val maxBytes = 256 * 1024L
                    if (logFile.length() > maxBytes) logFile.writeText("")
                    var written = logFile.length()
                    while (true) {
                        val line = reader.readLine() ?: break
                        if (written > maxBytes) {
                            logFile.writeText("")
                            written = 0
                        }
                        val out = "$line\n"
                        logFile.appendText(out)
                        written += out.length
                    }
                }
            }
        }, "osl-node-log").apply {
            isDaemon = true
            start()
        }
    }

    private fun refreshDnsServers(context: Context, dnsFile: File): String {
        val servers = runCatching {
            val cm = context.getSystemService(ConnectivityManager::class.java)
            val lp = cm?.getLinkProperties(cm.activeNetwork)
            extractDnsList(lp)
        }.getOrDefault("")
        runCatching { dnsFile.writeText(servers) }
        return servers
    }

    private fun extractDnsList(lp: LinkProperties?): String =
        lp?.dnsServers?.mapNotNull { it.hostAddress?.substringBefore('%') }?.distinct()?.joinToString(",").orEmpty()

    private fun registerDnsWatcher(context: Context, dnsFile: File) {
        if (!networkCallbackRegistered.compareAndSet(false, true)) return
        runCatching {
            val cm = context.getSystemService(ConnectivityManager::class.java) ?: return
            cm.registerDefaultNetworkCallback(object : ConnectivityManager.NetworkCallback() {
                override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
                    runCatching { dnsFile.writeText(extractDnsList(linkProperties)) }
                }

                override fun onAvailable(network: Network) {
                    refreshDnsServers(context, dnsFile)
                    nudgeMeshSync(reconnect = true, minIntervalMs = 1_500L)
                }
            })
        }
    }
}
