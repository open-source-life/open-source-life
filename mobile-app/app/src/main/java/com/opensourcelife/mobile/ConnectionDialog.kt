package com.opensourcelife.mobile

import android.view.LayoutInflater
import android.view.View
import androidx.appcompat.app.AlertDialog
import androidx.appcompat.app.AppCompatActivity
import androidx.core.view.isVisible
import androidx.core.widget.doAfterTextChanged
import com.google.android.material.dialog.MaterialAlertDialogBuilder
import com.opensourcelife.mobile.databinding.ConnectionBinding

/** Local mesh node controls: open full Mesh settings in the UI or optionally switch to a remote server. */
fun AppCompatActivity.showLocalNodeDialog(
    openMeshSettings: () -> Unit,
    useRemoteServer: () -> Unit,
): AlertDialog = MaterialAlertDialogBuilder(this)
    .setTitle(R.string.local_node_title)
    .setMessage(R.string.local_node_summary)
    .setPositiveButton(R.string.open_mesh_settings) { _, _ -> openMeshSettings() }
    .setNeutralButton(R.string.use_remote_server) { _, _ -> useRemoteServer() }
    .setNegativeButton(android.R.string.cancel, null)
    .show()

/** Editing the address or closing the dialog never navigates the open archive. */
fun AppCompatActivity.showConnectionDialog(
    config: ServerConfig,
    connect: (origin: String, token: String) -> Unit,
    browse: (origin: String) -> Unit,
    useLocalNode: (() -> Unit)? = null,
): AlertDialog {
    val builder = MaterialAlertDialogBuilder(this)
    val form = ConnectionBinding.inflate(LayoutInflater.from(builder.context))
    val paired = config.paired && !config.isLocalNode
    val server = form.server
    val token = form.token
    server.setText(if (config.isLocalNode) "https://open-source-life.com" else config.server)
    form.tokenField.isVisible = true
    val dialogBuilder = builder.setTitle(if (paired) R.string.owner else R.string.connection)
        .setView(form.root)
        .setNegativeButton(android.R.string.cancel, null)
    if (useLocalNode != null && LocalNodeManager.isAvailable(this)) {
        dialogBuilder.setPositiveButton(R.string.use_local_node) { _, _ -> useLocalNode() }
    }
    val dialog = dialogBuilder.show()

    fun address(): String? = runCatching { ServerOrigin.normalize(server.text?.toString().orEmpty()) }.getOrNull()
    fun refresh() {
        val same = address() == config.server
        dialog.setTitle(if (paired && same) R.string.owner else R.string.connection)
        form.connect.setText(R.string.connect)
        form.switchServer.isVisible = paired || !same
        form.switchServer.setText(if (same) R.string.disconnect else R.string.open_archive)
    }
    server.doAfterTextChanged { form.serverField.error = null; refresh() }
    token.doAfterTextChanged { form.tokenField.error = null }
    val apply = View.OnClickListener { button ->
        val origin = address()
        val value = token.text?.toString().orEmpty().trim()
        when {
            origin == null -> form.serverField.error = getString(R.string.invalid_address)
            button === form.switchServer -> {
                dialog.dismiss()
                browse(origin)
            }
            !ServerClient.validToken(value) -> form.tokenField.error = getString(R.string.invalid_token)
            else -> {
                dialog.dismiss()
                connect(origin, value)
            }
        }
    }
    form.switchServer.setOnClickListener(apply)
    form.connect.setOnClickListener(apply)
    refresh()
    return dialog
}
