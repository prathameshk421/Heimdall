# Magnitude Local Inference Setup for Heimdall

[Magnitude](https://github.com/magnitudedev/magnitude) compiles hardware-tuned kernels for your machine and streams large MoE models across GPU + RAM + NVMe SSD.

## 1. Install and Start Magnitude
```bash
curl -fsSL https://magnitude.dev/install.sh | sh
magnitude setup
magnitude catalog recommendations
magnitude catalog pull <MODEL_ID>
magnitude models load <MODEL_ID>
magnitude serve
```

## 2. Verify with Heimdall
```bash
heimdall inference detect
heimdall inference bench -url http://127.0.0.1:10100 -model <MODEL_ID> -backend magnitude
```

## 3. Configure `heimdall.toml`
```toml
[[model_providers]]
name = "magnitude"
base_url = "http://127.0.0.1:10100/inference/v1"
backend = "magnitude"
max_concurrent = 2
```
