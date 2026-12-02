package io.github.sidd065.agentcompanion.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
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
import io.github.sidd065.agentcompanion.ui.manage.ClaudeAuthStatusUi
import io.github.sidd065.agentcompanion.ui.manage.ClaudeSetupTokenSection
import io.github.sidd065.agentcompanion.ui.manage.claudeAuthStatusBadgeText
import io.github.sidd065.agentcompanion.ui.manage.claudeAuthStatusSubtitle
import io.github.sidd065.agentcompanion.ui.manage.extractClaudeSetupTokenFromText
import io.github.sidd065.agentcompanion.ui.manage.parseClaudeAuthStatus
import io.github.sidd065.agentcompanion.ui.theme.AppTheme
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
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
class ClaudeSetupTokenUiTest {
    @get:Rule
    val rule = createComposeRule()

    @Test
    fun extractsWrappedSetupTokenAndParsesAuthStatus() {
        val raw = listOf(
            "\u001B[32m✔ Long-lived authentication token created\u001B[0m",
            "",
            " Your OAuth token (valid for 1 year):",
            "",
            " sk-ant-oat01-AndroidWrappedPart1_ABCDEF1234567890",
            " WrappedPart2_9876543210_EndValue",
            "",
            " Store this token securely.",
        ).joinToString("\n")
        assertEquals(
            "sk-ant-oat01-AndroidWrappedPart1_ABCDEF1234567890WrappedPart2_9876543210_EndValue",
            extractClaudeSetupTokenFromText(raw),
        )
        assertEquals("", extractClaudeSetupTokenFromText("sk-ant-oat01-xyz..."))

        val parsed = parseClaudeAuthStatus(
            buildJsonObject {
                put("loggedIn", true)
                put("authMethod", "oauth_token")
                put("oauthTokenConfigured", true)
                put("oauthTokenSource", "providers")
            },
        )
        assertEquals("OAuth setup token ready", claudeAuthStatusBadgeText(parsed))
        assertTrue(claudeAuthStatusSubtitle(parsed).contains("CLAUDE_CODE_OAUTH_TOKEN (providers)"))
        assertTrue(claudeAuthStatusSubtitle(parsed).contains("Long-lived 1-year setup token"))
    }

    @Test
    fun rendersUnsignedAndConfiguredSetupTokenSectionsAndCapturesPng() {
        var ranSetup = false
        var openedPaste = false
        val unsignedAuth = ClaudeAuthStatusUi(loggedIn = false, authMethod = "none")
        val readyAuth = ClaudeAuthStatusUi(
            loggedIn = true,
            authMethod = "oauth_token",
            oauthTokenConfigured = true,
            oauthTokenSource = "providers",
        )

        rule.setContent {
            AppTheme(theme = "dark") {
                Surface(Modifier.fillMaxWidth()) {
                    Column(
                        Modifier.fillMaxWidth().padding(16.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                        Card(colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainer)) {
                            Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                ClaudeSetupTokenSection(
                                    auth = unsignedAuth,
                                    onRunSetupToken = { ranSetup = true },
                                    onOpenPasteDialog = { openedPaste = true },
                                )
                                HorizontalDivider()
                                ClaudeSetupTokenSection(
                                    auth = readyAuth,
                                    activeTermId = "t-setup-1",
                                    onRunSetupToken = {},
                                    onOpenPasteDialog = {},
                                )
                            }
                        }
                    }
                }
            }
        }

        rule.onNodeWithText("Not signed in").assertIsDisplayed()
        rule.onNodeWithText("OAuth setup token ready").assertIsDisplayed()
        rule.onNodeWithText("Stored: ***").assertIsDisplayed()
        rule.onNodeWithText("Paste setup token…").performClick()
        assertTrue(openedPaste)
        rule.onNodeWithText("Replace / clear token…").assertIsDisplayed()

        // Capture visual verification PNG
        val outDir = File(System.getenv("VISUAL_CLAUDE_SETUP_TOKEN_ANDROID_OUT") ?: "/tmp/visual-claude-setup-token-android")
        outDir.mkdirs()
        val bmp = rule.onRoot().captureToImage().asAndroidBitmap()
        val img = BufferedImage(bmp.width, bmp.height, BufferedImage.TYPE_INT_ARGB)
        for (y in 0 until bmp.height) {
            for (x in 0 until bmp.width) {
                img.setRGB(x, y, bmp.getPixel(x, y))
            }
        }
        ImageIO.write(img, "png", File(outDir, "android_claude_setup_token.png"))

        rule.onNodeWithText("Run claude setup-token").performClick()
        assertTrue(ranSetup)
    }
}
