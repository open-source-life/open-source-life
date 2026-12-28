package com.opensourcelife.mobile

import android.net.Uri
import android.provider.DocumentsContract
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class AndroidVaultStorageTest {
    private val extAuth = "com.android.externalstorage.documents"
    private val dlAuth = "com.android.providers.downloads.documents"

    @Test fun resolvesPrimaryHomeSdCardAndRawTreeIds() {
        assertEquals(
            "/storage/emulated/0/Documents/ObsidianVault",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "primary:Documents/ObsidianVault", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "primary:", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0/Documents/Life",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "home:Life", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0/Documents",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "home:", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/1234-5678/Vaults/Main",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "1234-5678:Vaults/Main", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0/Obsidian",
            AndroidVaultStorage.resolveTreeDocumentId(extAuth, "raw:/storage/emulated/0/Obsidian", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0/Download/Vault",
            AndroidVaultStorage.resolveTreeDocumentId(dlAuth, "raw:/storage/emulated/0/Download/Vault", "/storage/emulated/0"),
        )
        assertEquals(
            "/storage/emulated/0/Download",
            AndroidVaultStorage.resolveTreeDocumentId(dlAuth, "downloads", "/storage/emulated/0"),
        )
    }

    @Test fun rejectsCloudProvidersAndTraversalSegments() {
        assertNull(
            AndroidVaultStorage.resolveTreeDocumentId(
                "com.google.android.apps.docs.storage",
                "enc:1234",
                "/storage/emulated/0",
            ),
        )
        assertNull(
            AndroidVaultStorage.resolveTreeDocumentId(
                extAuth,
                "primary:Documents/../../data/user/0",
                "/storage/emulated/0",
            ),
        )
        assertNull(
            AndroidVaultStorage.resolveTreeDocumentId(
                extAuth,
                "raw:relative/path",
                "/storage/emulated/0",
            ),
        )
    }

    @Test fun buildsOpenTreeIntentWithInitialDocumentUri() {
        val intent = AndroidVaultStorage.buildOpenTreeIntent(
            currentPath = "/storage/emulated/0/Documents/MyVault",
            primaryRoot = "/storage/emulated/0",
        )
        assertEquals(android.content.Intent.ACTION_OPEN_DOCUMENT_TREE, intent.action)
        val initial = intent.getParcelableExtra(DocumentsContract.EXTRA_INITIAL_URI, Uri::class.java)
        assertNotNull(initial)
        assertEquals("primary:Documents/MyVault", DocumentsContract.getDocumentId(initial))
    }
}
