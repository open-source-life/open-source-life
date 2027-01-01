package com.opensourcelife.mobile

import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.net.HttpURLConnection
import java.net.Proxy
import java.net.URL
import java.net.URLEncoder

class ServerException(val status: Int) : IOException("Server returned HTTP $status")

class ServerClient(
    val origin: String,
    private val token: String = "",
    private val openConnection: (URL) -> HttpURLConnection = ::defaultOpenConnection,
) {
    init {
        require(ServerOrigin.normalize(origin) == origin)
        require(token.isEmpty() || validToken(token))
    }

    companion object {
        fun validToken(value: String) = value.isNotBlank() && value.length <= 4096 &&
            '\n' !in value && '\r' !in value

        /** Bypass system/VPN proxies for loopback addresses so local nodes always work offline. */
        fun defaultOpenConnection(url: URL): HttpURLConnection =
            (if (ServerOrigin.isLoopbackHost(url.host)) url.openConnection(Proxy.NO_PROXY) else url.openConnection()) as HttpURLConnection
    }

    data class Response(val json: JSONObject, val cookies: List<String>)

    fun sessionCookies(): List<String> {
        require(token.isNotBlank())
        return request("/auth/key", JSONObject().put("key", token)).cookies.also {
            check(it.isNotEmpty()) { "The server did not create an app session" }
        }
    }

    fun localSessionCookies(capability: String): List<String> {
        require(ServerOrigin.isLoopback(origin))
        require(validToken(capability))
        val encoded = URLEncoder.encode(capability, "UTF-8")
        val connection = openConnection(URL("$origin/auth/local?capability=$encoded"))
        try {
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 8_000
            connection.readTimeout = 12_000
            connection.requestMethod = "GET"
            val status = connection.responseCode
            if (status !in 200..299 && status != HttpURLConnection.HTTP_SEE_OTHER) throw ServerException(status)
            val cookies = connection.headerFields.entries.filter { it.key.equals("Set-Cookie", true) }.flatMap { it.value }
            check(cookies.isNotEmpty()) { "The local node did not create an app session" }
            return cookies
        } finally { connection.disconnect() }
    }

    /** Uploads a media or document file to the universal Wiki endpoint (`PUT /api/v1/wiki/file`). */
    fun putWikiFile(relPath: String, file: File, contentType: String): Response {
        require(relPath.isNotBlank() && !relPath.startsWith("/") && ".." !in relPath &&
            relPath.none { it == '#' || it == '\r' || it == '\n' || it == '\\' })
        require(file.isFile && file.length() > 0L) { "Recording file is empty" }
        val encoded = URLEncoder.encode(relPath, "UTF-8").replace("+", "%20")
        val connection = openConnection(URL("$origin/api/v1/wiki/file?path=$encoded"))
        try {
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 10_000
            connection.readTimeout = 60_000
            connection.requestMethod = "PUT"
            connection.doOutput = true
            connection.setRequestProperty("Accept", "application/json")
            connection.setRequestProperty("Content-Type", contentType)
            if (token.isNotEmpty()) connection.setRequestProperty("Authorization", "Bearer $token")
            connection.setFixedLengthStreamingMode(file.length())
            file.inputStream().use { input ->
                connection.outputStream.use { output ->
                    val buffer = ByteArray(16 * 1024)
                    while (true) {
                        val n = input.read(buffer)
                        if (n < 0) break
                        output.write(buffer, 0, n)
                    }
                }
            }
            return readJsonResponse(connection)
        } finally { connection.disconnect() }
    }

    fun request(path: String, body: JSONObject? = null): Response {
        require(path.startsWith("/") && !path.startsWith("//") &&
            path.none { it == '#' || it == '\r' || it == '\n' || it == '\\' })
        val connection = openConnection(URL(origin + path))
        try {
            connection.instanceFollowRedirects = false
            connection.connectTimeout = 8_000
            connection.readTimeout = 12_000
            connection.requestMethod = if (body == null) "GET" else "POST"
            connection.setRequestProperty("Accept", "application/json")
            if (token.isNotEmpty()) connection.setRequestProperty("Authorization", "Bearer $token")
            if (body != null) {
                val bytes = body.toString().toByteArray(Charsets.UTF_8)
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/json")
                connection.setFixedLengthStreamingMode(bytes.size)
                connection.outputStream.use { it.write(bytes) }
            }
            return readJsonResponse(connection)
        } finally { connection.disconnect() }
    }

    private fun readJsonResponse(connection: HttpURLConnection): Response {
        val status = connection.responseCode
        if (status !in 200..299) throw ServerException(status)
        val response = connection.inputStream.use { input ->
            val output = java.io.ByteArrayOutputStream()
            val buffer = ByteArray(8192)
            while (true) {
                val count = input.read(buffer)
                if (count < 0) break
                if (output.size() + count > 2 * 1024 * 1024) throw IOException("Server response too large")
                output.write(buffer, 0, count)
            }
            String(output.toByteArray(), Charsets.UTF_8)
        }
        val cookies = connection.headerFields.entries.filter { it.key.equals("Set-Cookie", true) }.flatMap { it.value }
        return Response(if (response.isBlank()) JSONObject() else JSONObject(response), cookies)
    }
}
