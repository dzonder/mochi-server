# Mochi Server

<p align="center">
  <img src="demo.gif" alt="Demo Animation" width="70%">
</p>

This is the Go server for the Mochi animatronics project. It brings
expressive robot eyes and quirky sounds to life, inspired by
[Huy Vector's video](https://www.youtube.com/watch?v=HIvB4Zc_rUo).
It optionally generates the emotions using GenAI (Gemini).

> **Inspired by:** [Huy Vector - Build Your Own Dasai Mochi Robot](https://www.youtube.com/watch?v=HIvB4Zc_rUo)

## How It Works

1.  **Listens for a Trigger:** The server runs on `localhost:5000` and waits
    for a `GET` request on its `/touch` endpoint. This request is sent by the
    ESP32 client when its touch sensor is activated.

2.  **Generates Animatronics Data:** Upon receiving a request, the server
    generates data for an animation and a corresponding sound.
    *   **Online Mode:** If a `GEMINI_API_KEY` is set as an environment
        variable, the server sends a creative prompt to the Gemini API to
        generate a unique, emotionally expressive animation and sound.
    *   **Offline Mode:** If the API key is not available, it falls back to a
        collection of pre-defined animations and sounds stored in
        `builtin.json`.

3.  **Sends Data to Client:** The server encodes the generated data into a
    compact hex format and sends it to the ESP32 client (expected at
    `http://localhost:5001`) via two `POST` requests:
    *   `/draw`: Sends the eye animation data.
    *   `/play`: Sends the sound data.

The generation and sending process runs in a background goroutine, allowing the
server to respond instantly to the ESP32's touch request.

## Setup & Usage

### Prerequisites

-   [Go](https://go.dev/doc/install) (version 1.21 or newer).
-   The [Mochi ESP32 Client](https://github.com/dzonder/mochi-esp32) set up and
    running on your network.

### Configuration

-   **Server Port:** The server runs on port `5000` by default.
-   **Client Address:** The server sends data to the ESP32 client at
    `http://localhost:5001`.
-   These values can be modified by changing the `serverPort` and
    `endpointBaseURL` constants in `main.go`.

### Running the Server

1.  **Clone the repository:**
    ```bash
    git clone https://github.com/dzonder/mochi-server.git
    cd mochi-server
    ```

2.  **(Optional) Online Mode:** To enable real-time AI generation, set your
    Gemini API key:
    ```bash
    # For PowerShell
    $env:GEMINI_API_KEY="YOUR_API_KEY"

    # For Bash/Zsh
    export GEMINI_API_KEY="YOUR_API_KEY"
    ```

3.  **Run the server:**
    ```bash
    go run .
    ```

The server is now running and waiting for a trigger from the ESP32 client.
