# Local image descriptions and exact text

Remedy reads exact text from the source file, browser document, or application accessibility tree when one is available. A screenshot alone does not provide verified text. Attach the original document or paste its text when punctuation, identifiers, or numbers matter.

## Optional local images

A compatible RMB model can describe images on this computer. For example, it can identify colors or summarize what appears in a photo.

1. Open **Settings → Models → Local models → Install or download a model** and install llama.cpp.
2. Choose a multimodal GGUF in Hugging Face and download its matching image projector. Select the GGUF and set **MMProj path** to the projector file path.
3. Choose **Use for chat** to start RMB. In **Settings → Models → Local image descriptions**, check whether the running model has an image projector.

The runtime and model are separate downloads. Remedy does not install a model during setup. Existing cloud vision models can still describe images when selected for chat.

## Troubleshooting

- **No image descriptions**. Check that the selected GGUF supports images and that its projector is loaded.
- **RMB fails to start**. Open Local models, check the runtime and GGUF paths, and try the CPU runtime or set GPU layers to zero.
- **Only a screenshot is available**. Ask for a visual description, or supply source text for exact transcription.

See [RMB local agent](20-rmb-local-agent.md) for setup and [Security & data](04-security-and-data.md) for details about provider requests.
