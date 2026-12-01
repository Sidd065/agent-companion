package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.material3.Surface
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.unit.dp
import io.github.sidd065.agentcompanion.core.SessionSummary
import io.github.sidd065.agentcompanion.ui.chat.ClaudeLimitBanner
import io.github.sidd065.agentcompanion.ui.chat.formatClaudeCountdown
import io.github.sidd065.agentcompanion.ui.chat.parseClaudeAutoResumeCommand
import io.github.sidd065.agentcompanion.ui.theme.AppTheme
import org.junit.Assert.assertEquals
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
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xhdpi")
class ClaudeAutoResumeBannerTest {
    @get:Rule
    val rule = createComposeRule()

    @Test
    fun helperFormattingAndSlashParsing() {
        assertEquals("0s", formatClaudeCountdown(0))
        assertEquals("45s", formatClaudeCountdown(45_000))
        assertEquals("2m 5s", formatClaudeCountdown(125_000))
        assertEquals("4h 58m", formatClaudeCountdown(4 * 3600_000L + 58 * 60_000L))

        assertEquals(true, parseClaudeAutoResumeCommand("", false).enabled)
        assertEquals(false, parseClaudeAutoResumeCommand("", true).enabled)
        assertEquals(true, parseClaudeAutoResumeCommand("on", false).enabled)
        assertEquals(false, parseClaudeAutoResumeCommand("off", true).enabled)
        assertTrue(parseClaudeAutoResumeCommand("cancel", true).cancelPending)
        assertTrue(parseClaudeAutoResumeCommand("now", true).resumeNow)
        assertEquals("", parseClaudeAutoResumeCommand("default", true).prompt)
        assertEquals("Continue tests", parseClaudeAutoResumeCommand("Continue tests", false).prompt)
    }

    @Test
    fun rendersLimitAndScheduledBannersAndActions() {
        val now = 1_796_050_000_000L
        var armed = false
        var lowPri = false
        var cancelled = false
        val limitedSession = SessionSummary(
            id = "s-claude-limit",
            agent = "claude",
            title = "Billing refactor",
            rateLimitedUntil = now + 4 * 3600_000L + 42 * 60_000L,
            rateLimitType = "five_hour",
            lowPriorityOffer = true,
        )
        val scheduledSession = limitedSession.copy(
            autoResumeEnabled = true,
            autoResumeAt = now + 4 * 3600_000L + 42 * 60_000L + 30_000L,
            autoResumePending = "Refactor billing parser",
        )

        rule.setContent {
            AppTheme(theme = "dark") {
                Surface(modifier = Modifier.fillMaxWidth()) {
                    Column(Modifier.fillMaxWidth()) {
                        ClaudeLimitBanner(
                            s = limitedSession,
                            onSchedule = { armed = true },
                            onCancelPending = {},
                            onResumeNow = {},
                            onEditPrompt = {},
                            onLowPriority = { lowPri = true },
                            nowMsOverride = now,
                        )
                        Spacer(Modifier.height(12.dp))
                        ClaudeLimitBanner(
                            s = scheduledSession,
                            onSchedule = {},
                            onCancelPending = { cancelled = true },
                            onResumeNow = {},
                            onEditPrompt = {},
                            onLowPriority = {},
                            nowMsOverride = now,
                        )
                    }
                }
            }
        }

        rule.onNodeWithText("Auto-resume").assertIsDisplayed().performClick()
        assertTrue(armed)
        rule.onNodeWithText("Cancel").assertIsDisplayed().performClick()
        assertTrue(cancelled)
        rule.onNodeWithText("Resume now").assertIsDisplayed()

        val outDir = System.getenv("VISUAL_ANDROID_OUT")
        if (!outDir.isNullOrBlank()) {
            val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
            val img = BufferedImage(bmp.width, bmp.height, BufferedImage.TYPE_INT_ARGB)
            val px = IntArray(bmp.width * bmp.height)
            bmp.getPixels(px, 0, bmp.width, 0, 0, bmp.width, bmp.height)
            img.setRGB(0, 0, bmp.width, bmp.height, px, 0, bmp.width)
            File(outDir).mkdirs()
            ImageIO.write(img, "PNG", File(outDir, "android_claude_limit_banner.png"))
        }
    }
}
