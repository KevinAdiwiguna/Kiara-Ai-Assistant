package voice

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	wavFormatPCM        = 1
	wavFormatExtensible = 0xFFFE
	wavHeaderSize       = 12
	wavChunkHeaderSize  = 8
	maxWAVChunks        = 64
)

type wavInfo struct {
	Format        int
	Channels      int
	SampleRate    int
	BitsPerSample int
	DataBytes     int64
}

func (i wavInfo) frameBytes() int {
	if i.Channels <= 0 || i.BitsPerSample <= 0 {
		return 0
	}
	return i.Channels * i.BitsPerSample / 8
}

func (i wavInfo) durationMS() int64 {
	frame := i.frameBytes()
	if frame <= 0 || i.SampleRate <= 0 {
		return 0
	}
	return i.DataBytes / int64(frame) * 1000 / int64(i.SampleRate)
}

func inspectWAV(path string) (wavInfo, error) {
	file, err := os.Open(path)
	if err != nil {
		return wavInfo{}, fmt.Errorf("tidak bisa membuka berkas audio: %w", err)
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil {
		return wavInfo{}, fmt.Errorf("tidak bisa membaca metadata audio: %w", err)
	}
	if stat.IsDir() {
		return wavInfo{}, fmt.Errorf("%s adalah direktori, bukan berkas audio", path)
	}
	if !stat.Mode().IsRegular() {
		return wavInfo{}, fmt.Errorf("%s bukan berkas reguler", path)
	}

	header := make([]byte, wavHeaderSize)
	if _, err := io.ReadFull(file, header); err != nil {
		return wavInfo{}, errors.New("berkas WAV terlalu pendek atau rusak")
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return wavInfo{}, errors.New("bukan berkas WAV (header RIFF/WAVE tidak ditemukan)")
	}

	info := wavInfo{}
	haveFormat := false
	haveData := false
	total := stat.Size()

	for chunk := 0; chunk < maxWAVChunks; chunk++ {
		chunkHeader := make([]byte, wavChunkHeaderSize)
		if _, err := io.ReadFull(file, chunkHeader); err != nil {
			break
		}
		identifier := string(chunkHeader[0:4])
		size := int64(binary.LittleEndian.Uint32(chunkHeader[4:8]))
		if size < 0 || size == 0xFFFFFFFF {
			return wavInfo{}, errors.New("ukuran chunk WAV tidak didukung")
		}

		switch identifier {
		case "fmt ":
			if size < 16 {
				return wavInfo{}, errors.New("chunk fmt WAV tidak valid")
			}
			payload := make([]byte, 16)
			if _, err := io.ReadFull(file, payload); err != nil {
				return wavInfo{}, errors.New("chunk fmt WAV terpotong")
			}
			if size > 16 {
				if _, err := file.Seek(size-16, io.SeekCurrent); err != nil {
					return wavInfo{}, errors.New("chunk fmt WAV terpotong")
				}
			}
			info.Format = int(binary.LittleEndian.Uint16(payload[0:2]))
			info.Channels = int(binary.LittleEndian.Uint16(payload[2:4]))
			info.SampleRate = int(binary.LittleEndian.Uint32(payload[4:8]))
			info.BitsPerSample = int(binary.LittleEndian.Uint16(payload[14:16]))
			haveFormat = true

		case "data":
			current, err := file.Seek(0, io.SeekCurrent)
			if err != nil {
				return wavInfo{}, errors.New("tidak bisa membaca posisi data WAV")
			}
			if current+size > total {
				return wavInfo{}, errors.New("data WAV terpotong")
			}
			info.DataBytes = size
			haveData = true
			if _, err := file.Seek(size, io.SeekCurrent); err != nil {
				return wavInfo{}, errors.New("data WAV terpotong")
			}

		default:
			if _, err := file.Seek(size, io.SeekCurrent); err != nil {
				return wavInfo{}, errors.New("chunk WAV tidak dikenal melewati akhir berkas")
			}
		}

		if size%2 == 1 {
			if _, err := file.Seek(1, io.SeekCurrent); err != nil {
				return wavInfo{}, errors.New("chunk WAV tidak valid")
			}
		}
		if haveFormat && haveData {
			break
		}
	}

	if !haveFormat {
		return wavInfo{}, errors.New("chunk fmt tidak ditemukan pada berkas WAV")
	}
	if !haveData {
		return wavInfo{}, errors.New("chunk data tidak ditemukan pada berkas WAV")
	}
	if info.Channels <= 0 || info.SampleRate <= 0 || info.BitsPerSample <= 0 {
		return wavInfo{}, errors.New("parameter audio WAV tidak valid")
	}
	if info.Format != wavFormatPCM && info.Format != wavFormatExtensible {
		return wavInfo{}, fmt.Errorf("format WAV %d tidak didukung; gunakan PCM", info.Format)
	}
	return info, nil
}

func (i wavInfo) requireSpeechInput() error {
	if i.SampleRate == 16000 && i.Channels == 1 && i.BitsPerSample == 16 {
		return nil
	}
	return fmt.Errorf(
		"audio harus WAV PCM 16 kHz mono 16-bit, bukan %d Hz %d kanal %d-bit; konversi dengan: ffmpeg -i input -ar 16000 -ac 1 -c:a pcm_s16le output.wav",
		i.SampleRate, i.Channels, i.BitsPerSample,
	)
}

func describeWAV(info wavInfo) string {
	return fmt.Sprintf("%d Hz, %d kanal, %d-bit", info.SampleRate, info.Channels, info.BitsPerSample)
}

func trimAudioPath(value string) string {
	return strings.TrimSpace(value)
}
