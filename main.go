package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"google.golang.org/genai"
)

//go:embed builtin.json
var builtinJSON []byte

// Set GEMINI_API_KEY in your environment to enable online mode.
const geminiModel = "gemini-2.5-flash"
const geminiTimeout = 3 * time.Minute

const geminiPrompt = `
As a creative expert, your task is to design assets for a simple, stationary robot.
Give it a unique personality by creating a facial expression and a voice.
First, choose a random emotion: happy, sad, angry, surprised, confused, neutral, or any other.

- Facial Expression (Animation):
	- Generate a sequence of parameters to animate the robot's eyes to express the emotion.
	- Assume that initial state is eyes closed, the following animation opens the eyes and then animates them.
	- The animation should be a short loop (3-12 keyframes).
	- For each keyframe, provide five floating-point numbers:
		1. pupil_y: Vertical position of the pupil (-1.0 to 1.0).
		2. pupil_x: Horizontal position of the pupil (-1.0 to 1.0).
		3. eyebrows_low: How much the eyebrows are lowered (0.0 for normal, 1.0 for fully lowered).
		4. pupil_size: Size of the pupil (0.0 for most calm to 1.0 for most agitated).
		5. eyebrow_angle: Angle of the eyebrows in degrees (-10.0 for most angry, to 10.0 for most surprised).
	- Make sure the animation reflects the chosen emotion and is smooth and expressive.

- Voice (Sound): Create a sound that represents the robot's voice and matches the chosen emotion.
    - Get inspired by R2D2 sounds.
	- The sound should be a short, quirky jingle or melody (3-7 notes).
	- Represent each note as two integers:
		- frequency (Hz), integer 0..65535. A frequency of 0 is a rest.
		- duration in milliseconds (ms), integer 0..65535.
		- make sure the notes are playable on a simple piezo buzzer (e.g., 200 Hz to 8000 Hz).

- Do NOT base64 encode. Do NOT hex encode. Only return the raw numbers in arrays.
- The response should be a single JSON object.`

var geminiConfig = &genai.GenerateContentConfig{
	ResponseMIMEType: "application/json",
	ResponseSchema: &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"animation_frames": {
				Type: genai.TypeArray,
				Items: &genai.Schema{
					Type:  genai.TypeArray,
					Items: &genai.Schema{Type: genai.TypeNumber},
				},
			},
			"sound_data": {
				Type: genai.TypeArray,
				Items: &genai.Schema{
					Type:  genai.TypeArray,
					Items: &genai.Schema{Type: genai.TypeInteger},
				},
			},
		},
		PropertyOrdering: []string{"animation_frames", "sound_data"},
	},
}

var offlineResponses = func() (responses []AnimatronicsJson) {
	if err := json.Unmarshal(builtinJSON, &responses); err != nil {
		log.Fatalf("Failed to parse builtin.json: %v", err)
	}
	return responses
}()

// This server will listen for GET requests at /touch, trigger the Gemini model to generate
// animation and sound data, and then send that data to the local endpoint.
const serverPort = "5000"

// The local endpoint to send the generated data to. This is the address of the microcontroller server.
const endpointBaseURL = "http://localhost:5001"

// AnimatronicsJson holds human-readable numeric data returned by the model or offline examples.
type AnimatronicsJson struct {
	AnimationFrames [][]float32 `json:"animation_frames"`
	SoundData       [][]int     `json:"sound_data"`
}

// AnimatronicsData holds the encoded structured data.
type AnimatronicsData struct {
	// Hex-encoded byte strings for communication to the ESP32 client.
	AnimationFrames string `json:"animation_frames"`
	SoundData       string `json:"sound_data"`
}

// encodeToHex converts numeric data to the expected hex-encoded byte strings.
// - Animation frames: for each keyframe, 5 float32 values, little-endian each.
// - Sound data: for each note, 2 bytes freq (uint16, big-endian) + 2 bytes duration (uint16, big-endian).
func encodeToHex(in *AnimatronicsJson) (*AnimatronicsData, error) {
	// Animation frames
	var animBuf bytes.Buffer
	for i, frame := range in.AnimationFrames {
		if len(frame) != 5 {
			return nil, fmt.Errorf("animation frame %d must have 5 values, got %d", i, len(frame))
		}
		for _, v := range frame {
			if err := binary.Write(&animBuf, binary.LittleEndian, v); err != nil {
				return nil, fmt.Errorf("failed to write animation frame %d: %w", i, err)
			}
		}
	}
	animHex := hex.EncodeToString(animBuf.Bytes())

	// Sound data
	var soundBuf bytes.Buffer
	for i, note := range in.SoundData {
		if len(note) != 2 {
			return nil, fmt.Errorf("sound note %d must have 2 values [freq, duration_ms], got %d", i, len(note))
		}
		if note[0] < 0 || note[0] > 65535 || note[1] < 0 || note[1] > 65535 {
			return nil, fmt.Errorf("sound note %d values out of uint16 range", i)
		}
		var b [4]byte
		binary.BigEndian.PutUint16(b[0:2], uint16(note[0]))
		binary.BigEndian.PutUint16(b[2:4], uint16(note[1]))
		if _, err := soundBuf.Write(b[:]); err != nil {
			return nil, fmt.Errorf("failed to write sound note %d: %w", i, err)
		}
	}
	soundHex := hex.EncodeToString(soundBuf.Bytes())

	return &AnimatronicsData{AnimationFrames: animHex, SoundData: soundHex}, nil
}

// generateAnimatronicsData sends a detailed prompt to Gemini and parses the response.
func generateAnimatronicsData(ctx context.Context, client *genai.Client) (*AnimatronicsData, error) {
	log.Println("🤖 Generating animatronics data...")
	var generated AnimatronicsJson
	if client == nil {
		generated = offlineResponses[rand.Intn(len(offlineResponses))]
	} else {
		resp, err := client.Models.GenerateContent(ctx, geminiModel, genai.Text(geminiPrompt), geminiConfig)
		if err != nil {
			return nil, fmt.Errorf("failed to generate content: %w", err)
		}
		if len(resp.Candidates) == 0 || len(resp.Candidates[0].Content.Parts) == 0 {
			return nil, fmt.Errorf("no content received from Gemini")
		}
		// Assuming the first part is the JSON content
		jsonText := resp.Candidates[0].Content.Parts[0].Text
		log.Println("✅ Received response from Gemini.")
		//log.Printf("Response: %s", jsonText)
		if err := json.Unmarshal([]byte(jsonText), &generated); err != nil {
			return nil, fmt.Errorf("failed to unmarshal numeric JSON: %w", err)
		}
	}
	data, err := encodeToHex(&generated)
	if err != nil {
		return nil, fmt.Errorf("failed to encode to hex: %w", err)
	}
	log.Println("✅ Parsed numeric data and encoded to hex.")
	return data, nil
}

// sendRequest is a helper to send a POST request to a specific endpoint path with form data.
func sendRequest(wg *sync.WaitGroup, path, paramName, paramValue string) {
	defer wg.Done()

	// Quit early if there's no data to send.
	if paramValue == "" {
		log.Printf("⚠️ Data for /%s is empty, skipping send.", path)
		return
	}

	// Construct the URL and the request body.
	fullURL := fmt.Sprintf("%s/%s", endpointBaseURL, path)
	data := url.Values{}
	data.Set(paramName, paramValue)

	log.Printf("-> Sending /%s POST request to endpoint...", path)
	resp, err := http.Post(fullURL, "application/x-www-form-urlencoded", bytes.NewBufferString(data.Encode()))
	if err != nil {
		log.Printf("ERROR sending /%s request: %v", path, err)
		return
	}
	defer resp.Body.Close()
	log.Printf("   .../%s request sent.", path)
}

// sendToEndpoint sends the generated animation and sound data to the endpoint concurrently.
func sendToEndpoint(data *AnimatronicsData) {
	var wg sync.WaitGroup
	wg.Add(2) // We have two tasks: sending animation and sending sound.

	go sendRequest(&wg, "draw", "frames", data.AnimationFrames)
	go sendRequest(&wg, "play", "sound", data.SoundData)

	wg.Wait() // Wait for both requests to complete.
	log.Println("✅ All data sent to endpoint.")
}

// touchHandler is the main handler for the /touch endpoint.
func touchHandler(client *genai.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		log.Println("Received /touch request!")
		// Respond to the endpoint's /touch request immediately.
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, "OK. Animatronics data generation initiated.")

		// Start the data generation and sending in a new goroutine.
		go func() {
			// Create a new background context for the long-running AI task.
			// This de-couples the AI generation from the incoming HTTP request's lifecycle.
			aiTaskCtx, cancel := context.WithTimeout(context.Background(), geminiTimeout)
			defer cancel()

			animatronicsData, err := generateAnimatronicsData(aiTaskCtx, client)
			if err != nil {
				log.Printf("ERROR generating data: %v", err)
				return
			}
			sendToEndpoint(animatronicsData)
		}()
	}
}

func main() {
	ctx := context.Background()

	// Set up the Gemini client once at startup, if an API key is available.
	var client *genai.Client
	if apiKey := os.Getenv("GEMINI_API_KEY"); apiKey != "" {
		c, err := genai.NewClient(ctx, &genai.ClientConfig{
			APIKey:  apiKey,
			Backend: genai.BackendGeminiAPI,
		})
		if err != nil {
			log.Fatalf("Failed to create genai client: %v", err)
		}
		client = c
		log.Println("✅ Gemini client created.")
	} else {
		log.Println("⚠️ GEMINI_API_KEY not set, client not created. Server will use offline responses.")
	}

	// Set up the HTTP server and handler.
	http.HandleFunc("/touch", touchHandler(client))

	log.Printf("🚀 Starting server on port %s", serverPort)
	log.Printf("Waiting for a GET request at http://localhost:%s/touch", serverPort)

	if err := http.ListenAndServe(":"+serverPort, nil); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
