package io.github.sidd065.agentcompanion.ui.files

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.ui.components.fmtBytes
import io.github.sidd065.agentcompanion.ui.theme.LocalExtra
import kotlinx.coroutines.delay

/**
 * Where an upload has got to: which file, how much of it, how fast, which of how many; and at the end what
 * arrived and what did not. [tasks] is one batch (the files of one pick).
 */
@Composable
internal fun UploadStatusBanner(tasks: List<UploadTask>, onCancel: () -> Unit, onDismiss: () -> Unit) {
    if (tasks.isEmpty()) return
    val ex = LocalExtra.current
    val running = tasks.firstOrNull { it.status == UploadStatus.Running }
    val queued = tasks.count { it.status == UploadStatus.Queued }
    val done = tasks.count { it.status == UploadStatus.Done }
    val failed = tasks.filter { it.status == UploadStatus.Failed }
    val cancelled = tasks.any { it.status == UploadStatus.Cancelled }
    val active = running != null || queued > 0
    // The speed is worked out again a couple of times a second (the upload itself reports once a chunk is in).
    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
    LaunchedEffect(active) {
        while (active) {
            delay(500)
            now = System.currentTimeMillis()
        }
    }
    // All of it arrived: said for a moment, then out of the way.
    val allArrived = !active && failed.isEmpty() && !cancelled
    LaunchedEffect(allArrived, tasks.first().batch) {
        if (allArrived) {
            delay(8_000)
            onDismiss()
        }
    }
    val bg = when {
        active || cancelled -> MaterialTheme.colorScheme.secondaryContainer
        failed.isNotEmpty() -> ex.danger.copy(alpha = 0.14f)
        else -> ex.success.copy(alpha = 0.14f)
    }
    Surface(color = bg, modifier = Modifier.fillMaxWidth().testTag("upload-banner")) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 8.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    val title = when {
                        running != null -> "Uploading ${running.fileName}" + (running.fraction?.let { " · ${(it * 100).toInt()}%" } ?: "")
                        active -> "Waiting to upload…"
                        failed.isNotEmpty() && done > 0 -> "Uploaded $done of ${tasks.size} · ${failed.size} failed"
                        failed.isNotEmpty() -> "Upload failed: ${failed.first().fileName}"
                        cancelled -> "Upload stopped" + if (done > 0) " · $done of ${tasks.size} uploaded" else ""
                        tasks.size == 1 -> "Uploaded ${tasks.first().fileName}"
                        else -> "Uploaded ${tasks.size} files"
                    }
                    Text(title, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis, modifier = Modifier.testTag("upload-title"))
                    val sub = when {
                        running != null -> listOfNotNull(
                            if (running.totalBytes > 0L) "${fmtBytes(running.doneBytes)} of ${fmtBytes(running.totalBytes)}" else "${fmtBytes(running.doneBytes)} sent",
                            running.speed(now).takeIf { it > 0L }?.let { "${fmtBytes(it)}/s" },
                            if (tasks.size > 1) "file ${tasks.indexOf(running) + 1} of ${tasks.size}" else null,
                        ).joinToString(" · ")
                        failed.isNotEmpty() -> failed.first().error ?: "Unknown error"
                        else -> "to " + tasks.first().dir
                    }
                    Text(sub, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
                if (active) {
                    TextButton(onClick = onCancel, modifier = Modifier.testTag("upload-cancel")) { Text("Cancel") }
                } else {
                    IconButton(onClick = onDismiss) { Icon(Icons.Outlined.Close, "Dismiss", Modifier.size(18.dp)) }
                }
            }
            if (running != null) {
                Spacer(Modifier.height(4.dp))
                val frac = running.fraction
                if (frac != null) {
                    LinearProgressIndicator(progress = { frac }, modifier = Modifier.fillMaxWidth().testTag("upload-progress"))
                } else {
                    LinearProgressIndicator(modifier = Modifier.fillMaxWidth().testTag("upload-progress"))
                }
            }
        }
    }
}
