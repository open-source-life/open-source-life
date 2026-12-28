package com.opensourcelife.mobile

import android.Manifest
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.os.storage.StorageManager
import android.provider.DocumentsContract
import android.provider.Settings
import java.io.File

/**
 * Resolves Android shared-storage permissions and SAF folder picker URIs into
 * real device filesystem paths so the local Go mesh node can sync directly with
 * an Obsidian vault folder outside the app sandbox.
 */
object AndroidVaultStorage {
    private const val EXTERNAL_STORAGE_AUTHORITY = "com.android.externalstorage.documents"
    private const val DOWNLOADS_AUTHORITY = "com.android.providers.downloads.documents"

    @Volatile internal var allFilesAccessOverride: Boolean? = null

    fun primaryStorageRoot(): String =
        runCatching { Environment.getExternalStorageDirectory().absolutePath }
            .getOrDefault("/storage/emulated/0")
            .trimEnd('/')
            .ifEmpty { "/storage/emulated/0" }

    fun hasAllFilesAccess(context: Context): Boolean {
        allFilesAccessOverride?.let { return it }
        return if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            runCatching { Environment.isExternalStorageManager() }.getOrDefault(false)
        } else {
            context.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) ==
                PackageManager.PERMISSION_GRANTED
        }
    }

    fun buildAllFilesAccessIntent(packageName: String): Intent =
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Intent(
                Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                Uri.fromParts("package", packageName, null),
            )
        } else {
            Intent(
                Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                Uri.fromParts("package", packageName, null),
            )
        }

    fun buildOpenTreeIntent(currentPath: String? = null, primaryRoot: String = primaryStorageRoot()): Intent =
        Intent(Intent.ACTION_OPEN_DOCUMENT_TREE).apply {
            addFlags(
                Intent.FLAG_GRANT_READ_URI_PERMISSION or
                    Intent.FLAG_GRANT_WRITE_URI_PERMISSION or
                    Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION or
                    Intent.FLAG_GRANT_PREFIX_URI_PERMISSION,
            )
            val initialUri = buildInitialDocumentUri(currentPath, primaryRoot)
            if (initialUri != null) {
                putExtra(DocumentsContract.EXTRA_INITIAL_URI, initialUri)
            }
        }

    internal fun buildInitialDocumentUri(currentPath: String?, primaryRoot: String = primaryStorageRoot()): Uri? {
        val cleanRoot = primaryRoot.trimEnd('/')
        val cleanPath = currentPath?.trim()?.trimEnd('/').orEmpty()
        val docId = when {
            cleanPath == cleanRoot -> "primary:"
            cleanPath.startsWith("$cleanRoot/") -> "primary:${cleanPath.removePrefix("$cleanRoot/")}"
            else -> "primary:"
        }
        return runCatching { DocumentsContract.buildDocumentUri(EXTERNAL_STORAGE_AUTHORITY, docId) }.getOrNull()
    }

    fun resolveTreeUriToPath(context: Context, uri: Uri): String? {
        if (uri.scheme.equals("file", ignoreCase = true)) {
            return normalizeAbsolutePath(uri.path)
        }
        val authority = uri.authority ?: return null
        val docId = runCatching { DocumentsContract.getTreeDocumentId(uri) }.getOrNull() ?: return null
        return resolveTreeDocumentId(
            authority = authority,
            docId = docId,
            primaryRoot = primaryStorageRoot(),
            volumePathResolver = { volumeId -> findVolumeDirectory(context, volumeId) },
        )
    }

    internal fun resolveTreeDocumentId(
        authority: String,
        docId: String,
        primaryRoot: String,
        volumePathResolver: (String) -> String? = { id -> "/storage/$id" },
    ): String? {
        val root = primaryRoot.trimEnd('/').ifEmpty { "/storage/emulated/0" }
        val trimmedId = docId.trim()
        if (trimmedId.isEmpty()) return null

        if (authority == DOWNLOADS_AUTHORITY) {
            return when {
                trimmedId.startsWith("raw:", ignoreCase = true) ->
                    normalizeAbsolutePath(trimmedId.substring(4))
                trimmedId.equals("downloads", ignoreCase = true) ->
                    joinRelative(root, Environment.DIRECTORY_DOWNLOADS)
                else -> null
            }
        }

        if (authority != EXTERNAL_STORAGE_AUTHORITY) {
            return null
        }

        val colon = trimmedId.indexOf(':')
        val volume = if (colon >= 0) trimmedId.substring(0, colon) else trimmedId
        val rel = if (colon >= 0) trimmedId.substring(colon + 1) else ""

        return when {
            volume.equals("raw", ignoreCase = true) -> normalizeAbsolutePath(rel)
            volume.equals("primary", ignoreCase = true) -> joinRelative(root, rel)
            volume.equals("home", ignoreCase = true) -> {
                val docsBase = joinRelative(root, Environment.DIRECTORY_DOCUMENTS) ?: return null
                joinRelative(docsBase, rel)
            }
            volume.isNotEmpty() && !volume.contains('/') && !volume.contains("..") -> {
                val base = volumePathResolver(volume)?.trimEnd('/')?.takeIf { it.startsWith("/") }
                    ?: "/storage/$volume"
                joinRelative(base, rel)
            }
            else -> null
        }
    }

    private fun findVolumeDirectory(context: Context, volumeId: String): String? {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            val sm = context.getSystemService(StorageManager::class.java)
            val match = sm?.storageVolumes?.firstOrNull { vol ->
                vol.uuid?.equals(volumeId, ignoreCase = true) == true
            }
            val dir = match?.directory?.absolutePath
            if (!dir.isNullOrBlank()) return dir
        }
        return "/storage/$volumeId"
    }

    private fun normalizeAbsolutePath(raw: String?): String? {
        val value = raw?.trim().orEmpty()
        if (!value.startsWith("/")) return null
        val parts = value.split('/')
        if (parts.any { it == ".." }) return null
        return File(value).normalize().path
    }

    private fun joinRelative(base: String, rel: String): String? {
        val cleanBase = base.trimEnd('/')
        if (!cleanBase.startsWith("/")) return null
        val cleanRel = rel.trim().trim('/')
        if (cleanRel.isEmpty()) return cleanBase
        val segments = cleanRel.split('/').filter { it.isNotEmpty() && it != "." }
        if (segments.any { it == ".." }) return null
        return if (segments.isEmpty()) cleanBase else "$cleanBase/${segments.joinToString("/")}"
    }
}
