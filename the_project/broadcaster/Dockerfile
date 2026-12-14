FROM python:3.12-slim
WORKDIR /app
RUN pip install --no-cache-dir nats-py
COPY broadcaster.py .
ENV PYTHONUNBUFFERED=1
CMD ["python", "broadcaster.py"]