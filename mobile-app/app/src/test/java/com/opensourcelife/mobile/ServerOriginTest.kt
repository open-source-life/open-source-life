package com.opensourcelife.mobile

import org.junit.Assert.*
import org.junit.Test

class ServerOriginTest {
    @Test fun explicitHttpsDefaultPortAndHostCaseAreEquivalent() {
        assertTrue(ServerOrigin.sameOrigin("https://EXAMPLE.test", "https://example.test:443/api/items"))
        assertEquals("https://example.test:8443", ServerOrigin.normalize(" https://EXAMPLE.test:8443/ "))
    }

    @Test fun credentialsAndUnrelatedOriginsCannotReceiveOwnerSession() {
        for (url in listOf("http://example.test", "https://example.test:8443", "https://example.test.evil.test",
            "https://user@example.test", "https://example.test@evil.test", "//example.test", "javascript:alert(1)", "")) {
            assertFalse(url, ServerOrigin.sameOrigin("https://example.test", url))
        }
        assertFalse(ServerOrigin.sameOrigin("", ""))
    }

    @Test fun serverSetupRejectsSecretsAndNonOriginAddresses() {
        for (url in listOf("http://example.test", "http://127.0.0.1", "http://127.0.0.1:0", "http://user@127.0.0.1:8080",
            "https://user:password@example.test", "https://example.test/path",
            "https://example.test?token=secret", "https://example.test#token", "https://example.test:0", "file:///tmp/archive")) {
            assertThrows(url, IllegalArgumentException::class.java) { ServerOrigin.normalize(url) }
        }
    }

    @Test fun localNodeLoopbackHttpOriginIsAllowedOnlyForLoopbackWithExplicitPort() {
        assertEquals("http://127.0.0.1:50957", ServerOrigin.normalize("http://127.0.0.1:50957/"))
        assertTrue(ServerOrigin.isLoopback("http://127.0.0.1:50957"))
        assertTrue(ServerOrigin.sameOrigin("http://127.0.0.1:50957", "http://127.0.0.1:50957/api/v1/bootstrap"))
        assertFalse(ServerOrigin.sameOrigin("http://127.0.0.1:50957", "http://127.0.0.1:9999/api/v1/bootstrap"))
        assertFalse(ServerOrigin.sameOrigin("http://127.0.0.1:50957", "https://example.test/"))
        assertFalse(ServerOrigin.isLoopback("https://127.0.0.1:50957"))
        assertFalse(ServerOrigin.isLoopback("http://example.test:8080"))
    }
}
