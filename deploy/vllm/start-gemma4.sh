#!/usr/bin/env bash
# Starts vLLM OpenAI-compatible server for Gemma 4 on GCP g2-standard-8 (1x NVIDIA L4 24GB, asia-south1 Mumbai).
# Usage: MODEL=google/gemma-4-31b-it ./start-gemma4.sh
# Faster option: MODEL=google/gemma-4-26b-a4b-it ./start-gemma4.sh
set -euo pipefail

MODEL="${MODEL:-google/gemma-4-31b-it}"
API_KEY="${VLLM_API_KEY:?set VLLM_API_KEY}"
PORT="${PORT:-8000}"

exec docker run --rm --gpus all \
  -p "${PORT}:8000" \
  -e HUGGING_FACE_HUB_TOKEN="${HF_TOKEN:-}" \
  -v vllm_hf_cache:/root/.cache/huggingface \
  vllm/vllm-openai:latest \
  --model "${MODEL}" \
  --api-key "${API_KEY}" \
  --max-model-len 8192 \
  --gpu-memory-utilization 0.90 \
  --dtype auto
