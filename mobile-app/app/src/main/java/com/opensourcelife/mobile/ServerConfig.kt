package com.opensourcelife.mobile

import android.content.Context
import android.content.SharedPreferences
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import java.net.URI
import java.security.KeyStore
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

object ServerOrigin {
    private fun isLoopbackHost(host: String?): Boolean =
        host.equals("127.0.0.1", ignoreCase = true) || host.equals("localhost", ignoreCase = true)

    fun isLoopback(origin: String): Boolean = runCatching {
        val uri = URI(origin.trim())
        uri.scheme == "http" && isLoopbackHost(uri.host) && uri.port in 1..65535 &&
            uri.userInfo == null && uri.rawQuery == null && uri.rawFragment == null &&
            (uri.path.isNullOrEmpty() || uri.path == "/")
    }.getOrDefault(false)

    fun normalize(input: String): String {
        val uri = URI(input.trim())
        val allowedHttpLoopback = uri.scheme == "http" && isLoopbackHost(uri.host) && uri.port in 1..65535
        require((uri.scheme == "https" || allowedHttpLoopback) && !uri.host.isNullOrBlank() && uri.userInfo == null &&
            uri.rawQuery == null && uri.rawFragment == null && (uri.path.isNullOrEmpty() || uri.path == "/") &&
            (uri.port == -1 || uri.port in 1..65535)) { "Enter the HTTPS address of your Open Source Life server, without a path." }
        return "${uri.scheme}://${uri.rawAuthority.lowercase()}"
    }
    fun sameOrigin(base: String, url: String): Boolean = runCatching {
        val a = URI(base); val b = URI(url)
        val schemeOk = (a.scheme == "https" && b.scheme == "https") ||
            (a.scheme == "http" && b.scheme == "http" && isLoopbackHost(a.host) && isLoopbackHost(b.host))
        val defaultPort = if (a.scheme == "https") 443 else 80
        schemeOk && !a.host.isNullOrBlank() && !b.host.isNullOrBlank() &&
            a.userInfo == null && a.host.equals(b.host, ignoreCase = true) &&
            (if (a.port == -1) defaultPort else a.port) == (if (b.port == -1) defaultPort else b.port) && b.userInfo == null
    }.getOrDefault(false)
}

data class ConnectionSnapshot(val origin: String, val token: String, val generation: Long)

class ServerConfig(context: Context) {
    private val appContext = context.applicationContext
    private val prefs = context.getSharedPreferences("connection", Context.MODE_PRIVATE)
    var server: String
        get() = prefs.getString("server", "https://open-source-life.com")!!
        set(value) { clearToken(value) }
    val useLocalNode: Boolean
        get() = synchronized(connectionLock) {
            if (prefs.contains("use_local_node")) prefs.getBoolean("use_local_node", false)
            else LocalNodeManager.isAvailable(appContext)
        }
    val isLocalNode: Boolean get() = ServerOrigin.isLoopback(server)
    val deviceId: String get() = synchronized(connectionLock) {
        prefs.getString("device_id", null) ?: UUID.randomUUID().toString().also {
            check(prefs.edit().putString("device_id", it).commit())
        }
    }
    val paired: Boolean get() = server.isNotBlank() && prefs.contains("token")
    val generation: Long get() = prefs.getLong("connection_generation", 0)
    fun snapshot(): ConnectionSnapshot = synchronized(connectionLock) {
        ConnectionSnapshot(server, token(), generation)
    }

    fun activateLocalNode(origin: String, token: String): ConnectionSnapshot = synchronized(connectionLock) {
        val next = ServerOrigin.normalize(origin)
        require(ServerOrigin.isLoopback(next)) { "Local node must use a loopback address" }
        require(ServerClient.validToken(token))
        val unchanged = server == next && paired && useLocalNode && token() == token
        if (unchanged) return@synchronized ConnectionSnapshot(next, token, generation)
        check(prefs.edit()
            .putBoolean("use_local_node", true)
            .putString("server", next)
            .putString("token", encrypt(token))
            .putLong("connection_generation", generation + 1)
            .commit()) { "Could not activate local node" }
        ConnectionSnapshot(next, token, generation)
    }

    fun enableLocalNodeMode() = synchronized(connectionLock) {
        check(prefs.edit().putBoolean("use_local_node", true).commit())
    }
    fun isCurrent(connection: ConnectionSnapshot): Boolean = synchronized(connectionLock) {
        paired && server == connection.origin && generation == connection.generation
    }
    /** A destination change and an old session response must never race. */
    fun ifCurrent(connection: ConnectionSnapshot, action: () -> Unit): Boolean = synchronized(connectionLock) {
        if (!isCurrent(connection)) false else { action(); true }
    }

    private fun key(): SecretKey {
        val keys = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (keys.getKey("osl-connection", null) as? SecretKey)?.let { return it }
        return KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore").apply {
            init(KeyGenParameterSpec.Builder("osl-connection", KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build())
        }.generateKey()
    }
    @Synchronized private fun encrypt(value: String): String {
        val c = Cipher.getInstance("AES/GCM/NoPadding").apply { init(Cipher.ENCRYPT_MODE, key()) }
        return Base64.encodeToString(c.iv + c.doFinal(value.toByteArray(Charsets.UTF_8)), Base64.NO_WRAP)
    }
    @Synchronized private fun decrypt(value: String): String {
        val bytes = Base64.decode(value, Base64.NO_WRAP)
        return Cipher.getInstance("AES/GCM/NoPadding").run {
            init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes.copyOfRange(0, 12)))
            String(doFinal(bytes.copyOfRange(12, bytes.size)), Charsets.UTF_8)
        }
    }
    private fun token(): String = prefs.getString("token", null)?.let(::decrypt).orEmpty()

    // Replace the previous origin and credential atomically, only after the new server responds.
    fun setTokenIfUnchanged(origin: String, expectedGeneration: Long, token: String, target: String = origin) = synchronized(connectionLock) {
        check(server == origin && generation == expectedGeneration) { "Connection changed. Please connect again." }
        require(ServerClient.validToken(token))
        val next = ServerOrigin.normalize(target)
        check(prefs.edit().putBoolean("use_local_node", ServerOrigin.isLoopback(next))
            .putString("server", next).putString("token", encrypt(token))
            .putLong("connection_generation", generation + 1).commit()) { "Could not save credentials" }
        ConnectionSnapshot(next, token, generation)
    }
    fun clearToken(origin: String = server) = synchronized(connectionLock) {
        val next = ServerOrigin.normalize(origin)
        check(prefs.edit().remove("token")
            .putBoolean("use_local_node", ServerOrigin.isLoopback(next))
            .putString("server", next)
            .putLong("connection_generation", generation + 1).commit())
    }

    companion object {
        private val connectionLock = Any()
    }
}
