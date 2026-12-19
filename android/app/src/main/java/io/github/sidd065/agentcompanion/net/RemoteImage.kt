package io.github.sidd065.agentcompanion.net

import coil3.ImageLoader
import coil3.decode.DataSource
import coil3.decode.ImageSource
import coil3.fetch.FetchResult
import coil3.fetch.Fetcher
import coil3.fetch.SourceFetchResult
import coil3.key.Keyer
import coil3.request.Options
import io.github.sidd065.agentcompanion.AppGraph
import okio.Buffer
import okio.FileSystem
import java.io.IOException

/**
 * An image on a host (a file path or a prompt attachment), loaded through the
 * encrypted RPC channel instead of plain HTTP. Use as Coil's `model`.
 *
 * [mtime] is when the file was last changed, where the caller knows it (0 if not): a file changed on the computer is
 * then fetched anew instead of shown from the caches as it was.
 */
data class RemoteImage(val hostId: String, val path: String? = null, val attachment: String? = null, val mtime: Long = 0)

/**
 * The bytes of the pictures fetched in the last two minutes, so that one decoded again at another size (zoomed
 * into, ZoomableImage) is not fetched again over the network. Small, and short-lived: a picture that changed on
 * the computer is fetched anew soon enough.
 */
internal object RecentImageBytes {
    private const val MAX_BYTES = 64L shl 20
    private const val KEEP_MS = 120_000L

    private class Entry(val bytes: ByteArray, val at: Long)

    private val map = LinkedHashMap<String, Entry>(8, 0.75f, true)
    private var total = 0L

    @Synchronized
    fun get(key: String): ByteArray? {
        val e = map[key] ?: return null
        if (System.currentTimeMillis() - e.at > KEEP_MS) {
            map.remove(key)
            total -= e.bytes.size
            return null
        }
        return e.bytes
    }

    @Synchronized
    fun put(key: String, bytes: ByteArray) {
        if (bytes.size > MAX_BYTES / 2) return
        map.remove(key)?.let { total -= it.bytes.size }
        map[key] = Entry(bytes, System.currentTimeMillis())
        total += bytes.size
        val it = map.entries.iterator()
        while (total > MAX_BYTES && it.hasNext()) {
            val e = it.next()
            if (e.key == key) continue
            total -= e.value.bytes.size
            it.remove()
        }
    }
}

class RemoteImageFetcher(private val data: RemoteImage, private val graph: AppGraph) : Fetcher {
    override suspend fun fetch(): FetchResult {
        val conn = graph.connection(data.hostId) ?: throw IOException("host is not configured")
        val key = "${data.hostId}|${data.path}|${data.attachment}|${data.mtime}"
        val bytes = RecentImageBytes.get(key) ?: when {
            data.attachment != null -> conn.readAttachment(data.attachment)
            data.path != null -> conn.readFileBytes(data.path, 40L shl 20)
            else -> throw IOException("nothing to load")
        }.also { RecentImageBytes.put(key, it) }
        return SourceFetchResult(
            source = ImageSource(Buffer().write(bytes), FileSystem.SYSTEM),
            mimeType = null,
            dataSource = DataSource.NETWORK,
        )
    }

    /** [graph] gives the app's graph at the time of each fetch. */
    class Factory(private val graph: () -> AppGraph) : Fetcher.Factory<RemoteImage> {
        override fun create(data: RemoteImage, options: Options, imageLoader: ImageLoader): Fetcher = RemoteImageFetcher(data, graph())
    }

    class Key : Keyer<RemoteImage> {
        override fun key(data: RemoteImage, options: Options): String = "${data.hostId}|${data.path}|${data.attachment}|${data.mtime}"
    }
}
