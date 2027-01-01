package com.opensourcelife.mobile

import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.InetAddress
import java.net.ServerSocket
import java.net.URL
import java.nio.file.Files
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], manifest = Config.NONE)
class ServerClientTest {
    private class Connection(private val status: Int = 200, private val response: ByteArray = "{}".toByteArray(),
                             private val cookie: Boolean = true) :
        HttpURLConnection(URL("https://example.test")) {
        var closed = false
        override fun connect() {}
        override fun disconnect() { closed = true }
        override fun usingProxy() = false
        override fun getResponseCode() = status
        override fun getInputStream() = ByteArrayInputStream(response)
        override fun getOutputStream() = ByteArrayOutputStream()
        override fun getHeaderFields(): Map<String, List<String>> =
            if (cookie) mapOf("set-cookie" to listOf("session=abc; HttpOnly; Secure")) else emptyMap()
    }

    @Test fun redirectsCannotForwardBearerTokens() {
        val connection = Connection(302)
        val client = ServerClient("https://example.test", "private-token") { connection }
        val error = assertThrows(ServerException::class.java) { client.request("/auth/key") }
        assertEquals(302, error.status)
        assertFalse(connection.instanceFollowRedirects)
        assertEquals("Bearer private-token", connection.getRequestProperty("Authorization"))
        assertTrue(connection.closed)
    }

    @Test fun oversizedResponsesFailBeforeParsingAndCloseConnection() {
        val connection = Connection(response = ByteArray(2 * 1024 * 1024 + 1) { ' '.code.toByte() })
        val client = ServerClient("https://example.test") { connection }
        assertThrows(IOException::class.java) { client.request("/api/session") }
        assertTrue(connection.closed)
    }

    @Test fun sessionCookiesAreReturnedForKeyLoginResponse() {
        val connection = Connection(status = 200, response = """{"ok":true}""".toByteArray())
        val cookies = ServerClient("https://example.test", "cluster-key") { connection }.sessionCookies()
        assertEquals(1, cookies.size)
        assertEquals("POST", connection.requestMethod)
        assertTrue(connection.closed)
    }

    @Test fun localSessionCookiesAcceptSeeOtherWithoutFollowingRedirects() {
        val connection = Connection(status = 303, response = byteArrayOf())
        val cookies = ServerClient("http://127.0.0.1:8080") { connection }.localSessionCookies("cap-token")
        assertEquals(1, cookies.size)
        assertEquals("GET", connection.requestMethod)
        assertFalse(connection.instanceFollowRedirects)
        assertTrue(connection.closed)
    }

    @Test fun sessionWithoutCookiesCannotReplaceAnotherAccount() {
        val connection = Connection(status = 204, response = byteArrayOf(), cookie = false)
        val client = ServerClient("https://example.test", "token") { connection }
        assertThrows(IllegalStateException::class.java) { client.sessionCookies() }
        assertEquals("POST", connection.requestMethod)
        assertTrue(connection.closed)
    }

    @Test fun invalidTokensNeverStartARequest() {
        for (value in listOf("", "   ", "a\nb", "a\rb", "x".repeat(4097))) {
            assertThrows(IllegalArgumentException::class.java) {
                ServerClient("https://example.test", value) { error("Unexpected network request") }.sessionCookies()
            }
        }
    }

    @Test fun localNodeReusesFreeLoopbackPortAndFallsBackWhenBusy() {
        val dir = Files.createTempDirectory("osl-port-test").toFile()
        try {
            val urlFile = File(dir, "service-url")
            val freePort = ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { it.localPort }
            urlFile.writeText("http://127.0.0.1:$freePort\n")
            assertEquals("127.0.0.1:$freePort", LocalNodeManager.chooseListenAddress(urlFile))

            ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { busy ->
                urlFile.writeText("http://127.0.0.1:${busy.localPort}\n")
                assertEquals("127.0.0.1:0", LocalNodeManager.chooseListenAddress(urlFile))
            }
        } finally {
            dir.deleteRecursively()
        }
    }

    @Test fun localNodeReadinessProbeVerifiesInstanceDigestOverHeadAuthLocal() {
        val capability = "test-local-capability-token"
        val expectedDigest = LocalNodeManager.sha256Hex(capability)
        ServerSocket(0, 1, InetAddress.getByName("127.0.0.1")).use { server ->
            val port = server.localPort
            val responder = Thread {
                repeat(2) { idx ->
                    server.accept().use { sock ->
                        val reader = sock.getInputStream().bufferedReader()
                        val requestLine = reader.readLine().orEmpty()
                        while (!reader.readLine().isNullOrEmpty()) { /* drain headers */ }
                        val digestHeader = if (idx == 0 && requestLine.startsWith("HEAD /auth/local")) expectedDigest else "wrong"
                        val resp = "HTTP/1.1 204 No Content\r\nX-OSL-Instance: $digestHeader\r\nConnection: close\r\n\r\n"
                        sock.getOutputStream().write(resp.toByteArray())
                        sock.getOutputStream().flush()
                    }
                }
            }.apply { start() }

            assertTrue(LocalNodeManager.probeReady("http://127.0.0.1:$port", capability))
            assertFalse(LocalNodeManager.probeReady("http://127.0.0.1:$port", capability))
            responder.join(3_000L)
        }
    }
}
