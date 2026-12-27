package com.opensourcelife.mobile

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [28], manifest = Config.NONE)
class ConnectionGenerationTest {
    private lateinit var context: Context
    @Before fun setup() {
        context = ApplicationProvider.getApplicationContext()
        context.getSharedPreferences("connection", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @Test fun selectingAPublicServerInvalidatesCredentials() {
        val config = ServerConfig(context)
        val prefs = context.getSharedPreferences("connection", Context.MODE_PRIVATE)
        prefs.edit().putString("token", "fixture").commit()
        val previous = config.generation
        config.clearToken("https://NEW.example/")
        assertEquals("https://new.example", config.server)
        assertEquals(previous + 1, config.generation)
        assertFalse(config.paired)
    }

    @Test fun staleSessionCannotApplyAfterChangingServer() {
        val config = ServerConfig(context)
        config.server = "https://first.example"
        // The generation check does not need to decrypt a token.
        context.getSharedPreferences("connection", Context.MODE_PRIVATE).edit().putString("token", "fixture").commit()
        val original = ConnectionSnapshot(config.server, "fixture", config.generation)
        assertTrue(config.isCurrent(original))
        config.clearToken()
        config.server = "https://second.example"
        context.getSharedPreferences("connection", Context.MODE_PRIVATE).edit().putString("token", "fixture2").commit()
        var applied = false
        assertFalse(config.ifCurrent(original) { applied = true })
        assertFalse(applied)
        assertThrows(IllegalStateException::class.java) {
            config.setTokenIfUnchanged(original.origin, original.generation, "late-response-token")
        }
    }
}
