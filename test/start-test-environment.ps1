# Test All Drivers Script
# Este script inicia todos los simuladores y el edge-node para testing

Write-Host "=============================================" -ForegroundColor Cyan
Write-Host "Sparkplug Host App - Driver Testing" -ForegroundColor Cyan
Write-Host "=============================================" -ForegroundColor Cyan
Write-Host ""

# Verificar dependencias
Write-Host "Verificando dependencias..." -ForegroundColor Yellow

# Check Python
try {
    $pythonVersion = python --version 2>&1
    Write-Host "✓ Python: $pythonVersion" -ForegroundColor Green
} catch {
    Write-Host "✗ Python no encontrado. Instalar desde https://www.python.org/" -ForegroundColor Red
    exit 1
}

# Check pymodbus
try {
    python -c "import pymodbus" 2>$null
    Write-Host "✓ pymodbus instalado" -ForegroundColor Green
} catch {
    Write-Host "✗ pymodbus no encontrado. Instalando..." -ForegroundColor Yellow
    pip install pymodbus
}

# Check asyncua
try {
    python -c "import asyncua" 2>$null
    Write-Host "✓ asyncua instalado" -ForegroundColor Green
} catch {
    Write-Host "✗ asyncua no encontrado. Instalando..." -ForegroundColor Yellow
    pip install asyncua
}

# Check Go
try {
    $goVersion = go version
    Write-Host "✓ Go: $goVersion" -ForegroundColor Green
} catch {
    Write-Host "✗ Go no encontrado. Instalar desde https://go.dev/" -ForegroundColor Red
    exit 1
}

# Check Mosquitto
$mosquittoRunning = Get-Process mosquitto -ErrorAction SilentlyContinue
if ($mosquittoRunning) {
    Write-Host "✓ Mosquitto MQTT broker ejecutándose" -ForegroundColor Green
} else {
    Write-Host "⚠ Mosquitto no detectado. Iniciando con Docker..." -ForegroundColor Yellow
    docker run -d -p 1883:1883 --name mosquitto-test eclipse-mosquitto 2>$null
    Start-Sleep -Seconds 2
    Write-Host "✓ Mosquitto iniciado en Docker" -ForegroundColor Green
}

Write-Host ""
Write-Host "Iniciando simuladores..." -ForegroundColor Yellow
Write-Host ""

# Ruta a los simuladores
$scriptPath = Split-Path -Parent $MyInvocation.MyCommand.Path
$simulatorsPath = Join-Path $scriptPath "simulators"

# Iniciar Modbus Server
Write-Host "Iniciando Modbus Server..." -ForegroundColor Cyan
$modbusJob = Start-Job -ScriptBlock {
    param($path)
    Set-Location $path
    python modbus_server.py
} -ArgumentList $simulatorsPath
Write-Host "✓ Modbus Server iniciado (Job ID: $($modbusJob.Id))" -ForegroundColor Green

Start-Sleep -Seconds 2

# Iniciar OPC-UA Server
Write-Host "Iniciando OPC-UA Server..." -ForegroundColor Cyan
$opcuaJob = Start-Job -ScriptBlock {
    param($path)
    Set-Location $path
    python opcua_server.py
} -ArgumentList $simulatorsPath
Write-Host "✓ OPC-UA Server iniciado (Job ID: $($opcuaJob.Id))" -ForegroundColor Green

Start-Sleep -Seconds 3

Write-Host ""
Write-Host "=============================================" -ForegroundColor Cyan
Write-Host "Servidores Iniciados" -ForegroundColor Cyan
Write-Host "=============================================" -ForegroundColor Cyan
Write-Host "Modbus TCP:  127.0.0.1:5020" -ForegroundColor White
Write-Host "OPC-UA:      opc.tcp://127.0.0.1:49320" -ForegroundColor White
Write-Host "MQTT Broker: tcp://127.0.0.1:1883" -ForegroundColor White
Write-Host ""

Write-Host "Ahora puedes iniciar el Edge Node:" -ForegroundColor Yellow
Write-Host "  cd .." -ForegroundColor White
Write-Host "  go run ./cmd/edge-node" -ForegroundColor White
Write-Host ""

Write-Host "Para monitorear mensajes MQTT:" -ForegroundColor Yellow
Write-Host "  mosquitto_sub -h localhost -t 'spBv1.0/#' -v" -ForegroundColor White
Write-Host ""

Write-Host "Presiona Ctrl+C para detener todos los simuladores..." -ForegroundColor Yellow
Write-Host ""

try {
    # Mantener el script ejecutándose y mostrar logs
    while ($true) {
        Start-Sleep -Seconds 5
        
        # Verificar que los jobs sigan vivos
        if ($modbusJob.State -ne 'Running') {
            Write-Host "⚠ Modbus Server detenido" -ForegroundColor Red
        }
        if ($opcuaJob.State -ne 'Running') {
            Write-Host "⚠ OPC-UA Server detenido" -ForegroundColor Red
        }
    }
} finally {
    Write-Host ""
    Write-Host "Deteniendo simuladores..." -ForegroundColor Yellow
    
    Stop-Job $modbusJob -ErrorAction SilentlyContinue
    Stop-Job $opcuaJob -ErrorAction SilentlyContinue
    Remove-Job $modbusJob -Force -ErrorAction SilentlyContinue
    Remove-Job $opcuaJob -Force -ErrorAction SilentlyContinue
    
    Write-Host "✓ Simuladores detenidos" -ForegroundColor Green
    Write-Host ""
    Write-Host "Para detener Mosquitto Docker:" -ForegroundColor Yellow
    Write-Host "  docker stop mosquitto-test" -ForegroundColor White
    Write-Host "  docker rm mosquitto-test" -ForegroundColor White
}
