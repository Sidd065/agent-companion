package io.github.sidd065.agentcompanion.ui

import android.graphics.Bitmap
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import io.github.sidd065.agentcompanion.core.AgentProfile
import io.github.sidd065.agentcompanion.core.AppJson
import io.github.sidd065.agentcompanion.core.ProviderConfig
import io.github.sidd065.agentcompanion.core.ProviderModelsResult
import io.github.sidd065.agentcompanion.core.SearchHit
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.ui.chat.Composer
import io.github.sidd065.agentcompanion.ui.chat.ComposerState
import io.github.sidd065.agentcompanion.ui.manage.buildAgyProviderUpsertConfig
import io.github.sidd065.agentcompanion.ui.sessions.SessionRow
import io.github.sidd065.agentcompanion.ui.theme.AppTheme
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.awt.image.BufferedImage
import java.io.File
import javax.imageio.ImageIO

@RunWith(RobolectricTestRunner::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [34], qualifiers = "w360dp-h800dp-xxhdpi")
class ExpandableComposerAndSearchTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun maybeSavePng(name: String, bitmap: Bitmap) {
        val outDir = System.getenv("VISUAL_NEW_OUT")?.takeIf { it.isNotBlank() } ?: return
        val dir = File(outDir).apply { mkdirs() }
        val w = bitmap.width
        val h = bitmap.height
        val pixels = IntArray(w * h)
        bitmap.getPixels(pixels, 0, w, 0, 0, w, h)
        val img = BufferedImage(w, h, BufferedImage.TYPE_INT_ARGB)
        img.setRGB(0, 0, w, h, pixels, 0, w)
        ImageIO.write(img, "png", File(dir, name))
    }

    @Test
    fun agyProviderUpsertPreservesRedactedGeminiKeyAndUpdatesBaseUrl() {
        val existing = ProviderConfig(
            id = "agy",
            name = "Antigravity (agy)",
            driver = "agy",
            enabled = true,
            builtin = true,
            env = mapOf(
                "GEMINI_API_KEY" to "***",
                "GOOGLE_GEMINI_BASE_URL" to "https://old.example.com",
            ),
        )
        val profile = AgentProfile(id = "agy", name = "Antigravity (agy)", driver = "agy", builtin = true)

        // Blank key keeps "***"
        val kept = buildAgyProviderUpsertConfig(existing, profile, "", false, "https://new.example.com", "gemini-4-neon-xhigh")
        assertEquals("***", kept.env?.get("GEMINI_API_KEY"))
        assertEquals("https://new.example.com", kept.env?.get("GOOGLE_GEMINI_BASE_URL"))
        assertEquals("gemini-4-neon-xhigh", kept.defaultModel)

        // Explicit clear sets ""
        val cleared = buildAgyProviderUpsertConfig(existing, profile, "", true, "", "")
        assertEquals("", cleared.env?.get("GEMINI_API_KEY"))
        assertEquals("", cleared.env?.get("GOOGLE_GEMINI_BASE_URL"))

        // Fresh config with no key keeps env null
        val fresh = buildAgyProviderUpsertConfig(null, profile, "", false, "", "")
        assertNull(fresh.env)
    }

    @Test
    fun searchHitAndProviderModelsDecodeNewFields() {
        val hit = AppJson.decodeFromString(
            SearchHit.serializer(),
            """{"kind":"message","sessionId":"s1","agent":"agy","matchKind":"thought","title":"Session 1","snippet":"Found needle in thought","updatedAt":12345}""",
        )
        assertEquals("agy", hit.agent)
        assertEquals("thought", hit.matchKind)
        assertEquals("Found needle in thought", hit.snippet)

        val models = AppJson.decodeFromString(
            ProviderModelsResult.serializer(),
            """{"provider":"agy","defaultModelId":"gemini-4-neon-xhigh","modelProvider":"gemini","geminiApiKeyConfigured":true,"models":[]}""",
        )
        assertEquals("gemini", models.modelProvider)
        assertTrue(models.geminiApiKeyConfigured)
        assertEquals("gemini-4-neon-xhigh", models.defaultModelId)
    }

    @Test
    fun mobileComposerExpandsToFullScreenPreservingTextAndSends() {
        val state = ComposerState()
        val multiLine = "This\nIs a\nMulti\nLine\nPrompt for agentc"
        state.setText(multiLine)
        var sentText: String? = null

        composeRule.setContent {
            AppTheme(theme = "dark") {
                Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                    Column(Modifier.fillMaxSize()) {
                        Spacer(Modifier.weight(1f))
                        Composer(
                            agentName = "Antigravity",
                            state = state,
                            busy = false,
                            delivery = "queue",
                            enterSends = false,
                            modelLabel = "Gemini 4 Neon (XHigh)",
                            thoughtLabel = "XHigh",
                            modeLabel = "Accept edits",
                            skipPerms = false,
                            commands = emptyList(),
                            focus = remember { FocusRequester() },
                            onSend = { text, _, _ -> sentText = text },
                            onStop = {},
                            onPickPhoto = {},
                            onPickFile = {},
                            onBrowseHost = {},
                            onModel = {},
                            onThinking = {},
                            onMode = {},
                            onLocalCommand = {},
                            complete = { emptyList() },
                        )
                    }
                }
            }
        }
        composeRule.waitForIdle()

        // 1. Expand button appears on multi-line prompt
        composeRule.onNodeWithTag("composer_expand_btn").assertIsDisplayed()
        maybeSavePng("android_composer_multiline_collapsed.png", composeRule.onRoot().captureToImage().asAndroidBitmap())

        // 2. Tap expand -> full-screen dialog opens with text intact
        composeRule.onNodeWithTag("composer_expand_btn").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("expanded_prompt_dialog").assertIsDisplayed()
        composeRule.onNodeWithTag("composer_collapse_btn").assertIsDisplayed()
        composeRule.onNodeWithTag("expanded_composer_send_btn").assertIsDisplayed()
        maybeSavePng("android_composer_expanded_fullscreen.png", composeRule.onNode(isDialog()).captureToImage().asAndroidBitmap())

        // 3. Collapse preserves text
        composeRule.onNodeWithTag("composer_collapse_btn").performClick()
        composeRule.waitForIdle()
        assertEquals(multiLine, state.value.text)

        // 4. Re-expand and send directly from full-screen editor
        composeRule.onNodeWithTag("composer_expand_btn").performClick()
        composeRule.waitForIdle()
        composeRule.onNodeWithTag("expanded_composer_send_btn").performClick()
        composeRule.waitForIdle()
        assertEquals(multiLine, sentText)
    }

    @Test
    fun sessionRowRendersFullTextSearchSnippet() {
        val sample = SessionSummary(
            id = "sess-42",
            agent = "agy",
            title = "Unrelated Session Title",
            cwd = "/home/siddharth/agy-comp-app",
            state = "history",
            updatedAt = System.currentTimeMillis() - 3600_000L,
            lastText = "Done.",
        )
        composeRule.setContent {
            AppTheme(theme = "dark") {
                Surface(Modifier.fillMaxWidth(), color = MaterialTheme.colorScheme.background) {
                    Box(Modifier.fillMaxWidth()) {
                        SessionRow(
                            s = sample,
                            home = "/home/siddharth",
                            host = "rpi",
                            matchSnippet = "…configure static tunnel on jdlf.cc for hyperdrive calibrator…",
                            matchKind = "thought",
                        )
                    }
                }
            }
        }
        composeRule.waitForIdle()
        maybeSavePng("android_search_row_snippet.png", composeRule.onRoot().captureToImage().asAndroidBitmap())
    }
}
